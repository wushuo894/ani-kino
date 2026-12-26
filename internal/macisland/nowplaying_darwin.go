//go:build darwin

package macisland

import (
	"log"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	mpNowPlayingPlaybackStatePlaying int64 = 1
	mpNowPlayingPlaybackStatePaused  int64 = 2
	mpNowPlayingPlaybackStateStopped int64 = 3

	mpNowPlayingMediaTypeVideo int64 = 2

	mpRemoteCommandSuccess int64 = 0
)

var (
	npMu        sync.Mutex
	npInited    bool
	npReady     bool
	npHandlers  RemoteHandlers
	npTargetObj objc.ID

	// 封面缓存：避免每秒进度刷新时重复解码 NSImage / 重建 Block
	npArtworkKey   string
	npArtworkObj   objc.ID
	npArtworkImg   objc.ID
	npArtworkBlock objc.Block

	// MediaPlayer 字符串常量（直接从框架动态符号读取）
	keyMPTitle            objc.ID
	keyMPArtist           objc.ID
	keyMPAlbumTitle       objc.ID
	keyMPPlaybackDuration objc.ID
	keyMPArtwork          objc.ID
	keyMPElapsedTime      objc.ID
	keyMPPlaybackRate     objc.ID
	keyMPDefaultRate      objc.ID
	keyMPMediaType        objc.ID

	// MediaPlayer 选择器
	selDefaultCenter      objc.SEL
	selSharedCmdCenter    objc.SEL
	selSetNowPlayingInfo  objc.SEL
	selSetPlaybackState   objc.SEL
	selInitBoundsHandler  objc.SEL
	selAddTargetAction    objc.SEL
	selSetEnabled         objc.SEL
	selSetPrefIntervals   objc.SEL
	selPlayCmd            objc.SEL
	selPauseCmd           objc.SEL
	selTogglePlayPauseCmd objc.SEL
	selStopCmd            objc.SEL
	selNextTrackCmd       objc.SEL
	selPrevTrackCmd       objc.SEL
	selChangePosCmd       objc.SEL
	selSkipForwardCmd     objc.SEL
	selSkipBackwardCmd    objc.SEL
	selPositionTime       objc.SEL
	selInterval           objc.SEL
)

func loadObjCStringConst(lib uintptr, symbol string) objc.ID {
	addr, err := purego.Dlsym(lib, symbol)
	if err != nil || addr == 0 {
		return 0
	}
	ptr := *(*unsafe.Pointer)(unsafe.Pointer(&addr))
	return *(*objc.ID)(ptr)
}

func initNowPlayingOnMain() {
	if npInited {
		return
	}
	npInited = true

	mpLib, err := purego.Dlopen("/System/Library/Frameworks/MediaPlayer.framework/MediaPlayer", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		log.Printf("[AniKino][macOS] 加载 MediaPlayer.framework 失败：%v", err)
		return
	}

	keyMPTitle = loadObjCStringConst(mpLib, "MPMediaItemPropertyTitle")
	keyMPArtist = loadObjCStringConst(mpLib, "MPMediaItemPropertyArtist")
	keyMPAlbumTitle = loadObjCStringConst(mpLib, "MPMediaItemPropertyAlbumTitle")
	keyMPPlaybackDuration = loadObjCStringConst(mpLib, "MPMediaItemPropertyPlaybackDuration")
	keyMPArtwork = loadObjCStringConst(mpLib, "MPMediaItemPropertyArtwork")
	keyMPElapsedTime = loadObjCStringConst(mpLib, "MPNowPlayingInfoPropertyElapsedPlaybackTime")
	keyMPPlaybackRate = loadObjCStringConst(mpLib, "MPNowPlayingInfoPropertyPlaybackRate")
	keyMPDefaultRate = loadObjCStringConst(mpLib, "MPNowPlayingInfoPropertyDefaultPlaybackRate")
	keyMPMediaType = loadObjCStringConst(mpLib, "MPNowPlayingInfoPropertyMediaType")

	selDefaultCenter = objc.RegisterName("defaultCenter")
	selSharedCmdCenter = objc.RegisterName("sharedCommandCenter")
	selSetNowPlayingInfo = objc.RegisterName("setNowPlayingInfo:")
	selSetPlaybackState = objc.RegisterName("setPlaybackState:")
	selInitBoundsHandler = objc.RegisterName("initWithBoundsSize:requestHandler:")
	selAddTargetAction = objc.RegisterName("addTarget:action:")
	selSetEnabled = objc.RegisterName("setEnabled:")
	selSetPrefIntervals = objc.RegisterName("setPreferredIntervals:")
	selPlayCmd = objc.RegisterName("playCommand")
	selPauseCmd = objc.RegisterName("pauseCommand")
	selTogglePlayPauseCmd = objc.RegisterName("togglePlayPauseCommand")
	selStopCmd = objc.RegisterName("stopCommand")
	selNextTrackCmd = objc.RegisterName("nextTrackCommand")
	selPrevTrackCmd = objc.RegisterName("previousTrackCommand")
	selChangePosCmd = objc.RegisterName("changePlaybackPositionCommand")
	selSkipForwardCmd = objc.RegisterName("skipForwardCommand")
	selSkipBackwardCmd = objc.RegisterName("skipBackwardCommand")
	selPositionTime = objc.RegisterName("positionTime")
	selInterval = objc.RegisterName("interval")

	// 动态注册 Objective-C 遥控命令接收类，避免为每个命令维护长期 Block
	nsObjectCls := objc.GetClass("NSObject")
	if nsObjectCls == 0 {
		return
	}

	selOnPlay := objc.RegisterName("onPlay:")
	selOnPause := objc.RegisterName("onPause:")
	selOnToggle := objc.RegisterName("onToggle:")
	selOnStop := objc.RegisterName("onStop:")
	selOnNext := objc.RegisterName("onNext:")
	selOnPrev := objc.RegisterName("onPrev:")
	selOnSeek := objc.RegisterName("onSeek:")
	selOnSkipFwd := objc.RegisterName("onSkipForward:")
	selOnSkipBack := objc.RegisterName("onSkipBackward:")

	cls := objc.GetClass("AniKinoRemoteCommandTarget")
	if cls == 0 {
		var regErr error
		cls, regErr = objc.RegisterClass(
			"AniKinoRemoteCommandTarget",
			nsObjectCls,
			nil,
			nil,
			[]objc.MethodDef{
				{
					Cmd: selOnPlay,
					Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) int64 {
						npMu.Lock()
						cb := npHandlers.OnPlay
						npMu.Unlock()
						if cb != nil {
							go cb()
						}
						return mpRemoteCommandSuccess
					},
				},
				{
					Cmd: selOnPause,
					Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) int64 {
						npMu.Lock()
						cb := npHandlers.OnPause
						npMu.Unlock()
						if cb != nil {
							go cb()
						}
						return mpRemoteCommandSuccess
					},
				},
				{
					Cmd: selOnToggle,
					Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) int64 {
						npMu.Lock()
						cb := npHandlers.OnTogglePause
						npMu.Unlock()
						if cb != nil {
							go cb()
						}
						return mpRemoteCommandSuccess
					},
				},
				{
					Cmd: selOnStop,
					Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) int64 {
						npMu.Lock()
						cb := npHandlers.OnStop
						npMu.Unlock()
						if cb != nil {
							go cb()
						}
						return mpRemoteCommandSuccess
					},
				},
				{
					Cmd: selOnNext,
					Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) int64 {
						npMu.Lock()
						cb := npHandlers.OnNext
						npMu.Unlock()
						if cb != nil {
							go cb()
						}
						return mpRemoteCommandSuccess
					},
				},
				{
					Cmd: selOnPrev,
					Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) int64 {
						npMu.Lock()
						cb := npHandlers.OnPrevious
						npMu.Unlock()
						if cb != nil {
							go cb()
						}
						return mpRemoteCommandSuccess
					},
				},
				{
					Cmd: selOnSeek,
					Fn: func(_ objc.ID, _ objc.SEL, evt objc.ID) int64 {
						if evt == 0 {
							return mpRemoteCommandSuccess
						}
						pos := objc.Send[float64](evt, selPositionTime)
						npMu.Lock()
						cb := npHandlers.OnSeek
						npMu.Unlock()
						if cb != nil {
							go cb(pos)
						}
						return mpRemoteCommandSuccess
					},
				},
				{
					Cmd: selOnSkipFwd,
					Fn: func(_ objc.ID, _ objc.SEL, evt objc.ID) int64 {
						sec := 10.0
						if evt != 0 {
							if v := objc.Send[float64](evt, selInterval); v > 0 {
								sec = v
							}
						}
						npMu.Lock()
						cb := npHandlers.OnSkipForward
						npMu.Unlock()
						if cb != nil {
							go cb(sec)
						}
						return mpRemoteCommandSuccess
					},
				},
				{
					Cmd: selOnSkipBack,
					Fn: func(_ objc.ID, _ objc.SEL, evt objc.ID) int64 {
						sec := 10.0
						if evt != 0 {
							if v := objc.Send[float64](evt, selInterval); v > 0 {
								sec = v
							}
						}
						npMu.Lock()
						cb := npHandlers.OnSkipBackward
						npMu.Unlock()
						if cb != nil {
							go cb(sec)
						}
						return mpRemoteCommandSuccess
					},
				},
			},
		)
		if regErr != nil {
			log.Printf("[AniKino][macOS] 注册遥控目标类失败：%v", regErr)
			return
		}
	}

	npTargetObj = objc.ID(cls).Send(selAlloc).Send(selInit)
	cmdCenterCls := objc.GetClass("MPRemoteCommandCenter")
	if cmdCenterCls == 0 {
		return
	}
	center := objc.ID(cmdCenterCls).Send(selSharedCmdCenter)
	if center == 0 {
		return
	}

	bindCmd := func(cmdSel, actionSel objc.SEL, enabled bool) objc.ID {
		cmd := center.Send(cmdSel)
		if cmd == 0 {
			return 0
		}
		cmd.Send(selSetEnabled, enabled)
		cmd.Send(selAddTargetAction, npTargetObj, actionSel)
		return cmd
	}

	bindCmd(selPlayCmd, selOnPlay, true)
	bindCmd(selPauseCmd, selOnPause, true)
	bindCmd(selTogglePlayPauseCmd, selOnToggle, true)
	bindCmd(selStopCmd, selOnStop, true)
	bindCmd(selNextTrackCmd, selOnNext, false)
	bindCmd(selPrevTrackCmd, selOnPrev, false)
	bindCmd(selChangePosCmd, selOnSeek, true)

	// 快进 / 快退默认 10 秒，兼容灵动岛与 AirPods 长按/多击操控
	nsArrayCls := objc.GetClass("NSArray")
	if nsArrayCls != 0 {
		intervals := objc.ID(nsArrayCls).Send(selArrayWithObject, nsNumberDouble(10))
		if fwd := bindCmd(selSkipForwardCmd, selOnSkipFwd, true); fwd != 0 {
			fwd.Send(selSetPrefIntervals, intervals)
		}
		if back := bindCmd(selSkipBackwardCmd, selOnSkipBack, true); back != 0 {
			back.Send(selSetPrefIntervals, intervals)
		}
	}

	npReady = true
}

func releaseArtworkOnMain() {
	if npArtworkObj != 0 {
		npArtworkObj.Send(selRelease)
		npArtworkObj = 0
	}
	if npArtworkImg != 0 {
		npArtworkImg.Send(selRelease)
		npArtworkImg = 0
	}
	if npArtworkBlock != 0 {
		npArtworkBlock.Release()
		npArtworkBlock = 0
	}
	npArtworkKey = ""
}

func ensureArtworkOnMain(key string, raw []byte) objc.ID {
	if key == "" || len(raw) == 0 {
		return npArtworkObj
	}
	if key == npArtworkKey && npArtworkObj != 0 {
		return npArtworkObj
	}
	img := nsImageFromBytes(raw)
	if img == 0 {
		return npArtworkObj
	}
	artworkCls := objc.GetClass("MPMediaItemArtwork")
	if artworkCls == 0 {
		img.Send(selRelease)
		return 0
	}
	sz := objc.Send[nsSize](img, selSize)
	if sz.Width <= 0 || sz.Height <= 0 {
		sz = nsSize{Width: 512, Height: 512}
	}

	releaseArtworkOnMain()
	npArtworkImg = img
	npArtworkKey = key
	imgCopy := img
	blk := objc.NewBlock(func(_ objc.Block, _ nsSize) objc.ID {
		return imgCopy
	})
	art := objc.ID(artworkCls).Send(selAlloc).Send(selInitBoundsHandler, sz, blk)
	if art == 0 {
		blk.Release()
		releaseArtworkOnMain()
		return 0
	}
	npArtworkBlock = blk
	npArtworkObj = art
	return npArtworkObj
}

// SetWindowHandle 在 macOS 上无需绑定窗口句柄。
func SetWindowHandle(_ uintptr) {}

// InitNowPlaying 初始化 macOS 系统媒体控制中心（MPNowPlayingInfoCenter + MPRemoteCommandCenter）。
func InitNowPlaying(handlers RemoteHandlers) {
	npMu.Lock()
	npHandlers = handlers
	npMu.Unlock()

	runOnMainAsync(func() {
		initNowPlayingOnMain()
	})
}

// UpdateNowPlaying 向 macOS 系统媒体中心与灵动岛同步当前播放元数据、进度与可切集状态。
func UpdateNowPlaying(info NowPlayingInfo) {
	runOnMainAsync(func() {
		initNowPlayingOnMain()
		if !npReady {
			return
		}
		infoCenterCls := objc.GetClass("MPNowPlayingInfoCenter")
		dictCls := objc.GetClass("NSMutableDictionary")
		if infoCenterCls == 0 || dictCls == 0 {
			return
		}
		center := objc.ID(infoCenterCls).Send(selDefaultCenter)
		if center == 0 {
			return
		}

		dict := objc.ID(dictCls).Send(selDictionary)
		if dict == 0 {
			return
		}
		if keyMPTitle != 0 && info.Title != "" {
			dict.Send(selSetObjectForKey, nsString(info.Title), keyMPTitle)
		}
		if keyMPArtist != 0 && info.Artist != "" {
			dict.Send(selSetObjectForKey, nsString(info.Artist), keyMPArtist)
		}
		if keyMPAlbumTitle != 0 && info.Album != "" {
			dict.Send(selSetObjectForKey, nsString(info.Album), keyMPAlbumTitle)
		}
		if keyMPPlaybackDuration != 0 && info.DurationSec > 0 {
			dict.Send(selSetObjectForKey, nsNumberDouble(info.DurationSec), keyMPPlaybackDuration)
		}
		if keyMPElapsedTime != 0 && info.ElapsedSec >= 0 {
			dict.Send(selSetObjectForKey, nsNumberDouble(info.ElapsedSec), keyMPElapsedTime)
		}
		rate := 0.0
		if info.Playing {
			rate = info.PlaybackRate
			if rate <= 0 {
				rate = 1.0
			}
		}
		if keyMPPlaybackRate != 0 {
			dict.Send(selSetObjectForKey, nsNumberDouble(rate), keyMPPlaybackRate)
		}
		if keyMPDefaultRate != 0 {
			dict.Send(selSetObjectForKey, nsNumberDouble(1.0), keyMPDefaultRate)
		}
		if keyMPMediaType != 0 {
			dict.Send(selSetObjectForKey, nsNumberInt(mpNowPlayingMediaTypeVideo), keyMPMediaType)
		}
		if keyMPArtwork != 0 {
			if art := ensureArtworkOnMain(info.ArtworkKey, info.ArtworkBytes); art != 0 {
				dict.Send(selSetObjectForKey, art, keyMPArtwork)
			}
		}

		center.Send(selSetNowPlayingInfo, dict)
		if info.Playing {
			center.Send(selSetPlaybackState, mpNowPlayingPlaybackStatePlaying)
		} else {
			center.Send(selSetPlaybackState, mpNowPlayingPlaybackStatePaused)
		}

		// 同步上一集 / 下一集按钮的可用状态
		if cmdCenterCls := objc.GetClass("MPRemoteCommandCenter"); cmdCenterCls != 0 {
			if cmdCenter := objc.ID(cmdCenterCls).Send(selSharedCmdCenter); cmdCenter != 0 {
				if nextCmd := cmdCenter.Send(selNextTrackCmd); nextCmd != 0 {
					nextCmd.Send(selSetEnabled, info.CanNext)
				}
				if prevCmd := cmdCenter.Send(selPrevTrackCmd); prevCmd != 0 {
					prevCmd.Send(selSetEnabled, info.CanPrevious)
				}
			}
		}
	})
}

// ClearNowPlaying 停止播放时清空系统媒体中心状态并释放封面缓存。
func ClearNowPlaying() {
	runOnMainAsync(func() {
		if !npReady {
			return
		}
		releaseArtworkOnMain()
		if infoCenterCls := objc.GetClass("MPNowPlayingInfoCenter"); infoCenterCls != 0 {
			if center := objc.ID(infoCenterCls).Send(selDefaultCenter); center != 0 {
				center.Send(selSetNowPlayingInfo, objc.ID(0))
				center.Send(selSetPlaybackState, mpNowPlayingPlaybackStateStopped)
			}
		}
	})
}
