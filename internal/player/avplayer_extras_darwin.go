//go:build darwin

package player

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/wushuo894/ani-kino/internal/model"
)

// audioStreamBasicDesc 对应 CoreAudio 的 AudioStreamBasicDescription ABI（40 字节）。
type audioStreamBasicDesc struct {
	sampleRate       float64
	formatID         uint32
	formatFlags      uint32
	bytesPerPacket   uint32
	framesPerPacket  uint32
	bytesPerFrame    uint32
	channelsPerFrame uint32
	bitsPerChannel   uint32
	reserved         uint32
}

var avExtrasRuntime struct {
	once sync.Once

	audible         objc.ID
	mediaTypeVideo  objc.ID
	mediaTypeAudio  objc.ID
	gravityAspect   objc.ID
	gravityFill     objc.ID
	gravityResize   objc.ID
	pitchTimeDomain objc.ID
	pitchVarispeed  objc.ID
	pixelFmtKey     objc.ID
	colorPrimaries  uintptr
	transferFunc    uintptr
	ycbcrMatrix     uintptr
	extAtomsKey     uintptr
	pipClass        objc.Class
	hasVideoCapture bool
	hasCoreMedia    bool

	cvLock   func(uintptr, uint64) int32
	cvUnlock func(uintptr, uint64) int32
	cvWidth  func(uintptr) uintptr
	cvHeight func(uintptr) uintptr
	cvStride func(uintptr) uintptr
	cvBase   func(uintptr) unsafe.Pointer
	cvFree   func(uintptr)

	cmSubType   func(uintptr) uint32
	cmExtension func(uintptr, uintptr) objc.ID
	cmAudioASBD func(uintptr) *audioStreamBasicDesc
}

func initAVExtrasRuntime(avFoundationLib uintptr) {
	avExtrasRuntime.once.Do(func() {
		loadSymID := func(lib uintptr, name string) objc.ID {
			if sym, err := purego.Dlsym(lib, name); err == nil && sym != 0 {
				return readObjCGlobalID(sym)
			}
			return 0
		}
		avExtrasRuntime.audible = loadSymID(avFoundationLib, "AVMediaCharacteristicAudible")
		avExtrasRuntime.mediaTypeVideo = loadSymID(avFoundationLib, "AVMediaTypeVideo")
		avExtrasRuntime.mediaTypeAudio = loadSymID(avFoundationLib, "AVMediaTypeAudio")
		avExtrasRuntime.gravityAspect = loadSymID(avFoundationLib, "AVLayerVideoGravityResizeAspect")
		avExtrasRuntime.gravityFill = loadSymID(avFoundationLib, "AVLayerVideoGravityResizeAspectFill")
		avExtrasRuntime.gravityResize = loadSymID(avFoundationLib, "AVLayerVideoGravityResize")
		avExtrasRuntime.pitchTimeDomain = loadSymID(avFoundationLib, "AVAudioTimePitchAlgorithmTimeDomain")
		avExtrasRuntime.pitchVarispeed = loadSymID(avFoundationLib, "AVAudioTimePitchAlgorithmVarispeed")

		if cv, err := purego.Dlopen("/System/Library/Frameworks/CoreVideo.framework/CoreVideo", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			avExtrasRuntime.pixelFmtKey = loadSymID(cv, "kCVPixelBufferPixelFormatTypeKey")
			avExtrasRuntime.colorPrimaries = uintptr(loadSymID(cv, "kCVImageBufferColorPrimariesKey"))
			avExtrasRuntime.transferFunc = uintptr(loadSymID(cv, "kCVImageBufferTransferFunctionKey"))
			avExtrasRuntime.ycbcrMatrix = uintptr(loadSymID(cv, "kCVImageBufferYCbCrMatrixKey"))
			purego.RegisterLibFunc(&avExtrasRuntime.cvLock, cv, "CVPixelBufferLockBaseAddress")
			purego.RegisterLibFunc(&avExtrasRuntime.cvUnlock, cv, "CVPixelBufferUnlockBaseAddress")
			purego.RegisterLibFunc(&avExtrasRuntime.cvWidth, cv, "CVPixelBufferGetWidth")
			purego.RegisterLibFunc(&avExtrasRuntime.cvHeight, cv, "CVPixelBufferGetHeight")
			purego.RegisterLibFunc(&avExtrasRuntime.cvStride, cv, "CVPixelBufferGetBytesPerRow")
			purego.RegisterLibFunc(&avExtrasRuntime.cvBase, cv, "CVPixelBufferGetBaseAddress")
			purego.RegisterLibFunc(&avExtrasRuntime.cvFree, cv, "CVPixelBufferRelease")
			avExtrasRuntime.hasVideoCapture = avExtrasRuntime.pixelFmtKey != 0
		}
		if cm, err := purego.Dlopen("/System/Library/Frameworks/CoreMedia.framework/CoreMedia", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			avExtrasRuntime.extAtomsKey = uintptr(loadSymID(cm, "kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms"))
			purego.RegisterLibFunc(&avExtrasRuntime.cmSubType, cm, "CMFormatDescriptionGetMediaSubType")
			purego.RegisterLibFunc(&avExtrasRuntime.cmExtension, cm, "CMFormatDescriptionGetExtension")
			purego.RegisterLibFunc(&avExtrasRuntime.cmAudioASBD, cm, "CMAudioFormatDescriptionGetStreamBasicDescription")
			avExtrasRuntime.hasCoreMedia = true
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/AVKit.framework/AVKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			avExtrasRuntime.pipClass = objc.GetClass("AVPictureInPictureController")
		}
	})
}

// ---- 画面比例（videoGravity） ----

func (p *darwinAVPlayer) applyAspectModeLocked() {
	if p.layer == 0 {
		return
	}
	var gravity objc.ID
	switch normalizeAspectMode(p.aspectMode) {
	case "fill":
		gravity = avExtrasRuntime.gravityFill
	case "stretch":
		gravity = avExtrasRuntime.gravityResize
	default:
		gravity = avExtrasRuntime.gravityAspect
	}
	if gravity != 0 {
		avSend[struct{}](p.layer, "setVideoGravity:", gravity)
	}
}

func (p *darwinAVPlayer) setAspectMode(mode string) error {
	var err error
	onAVMain(func() {
		if p.player == 0 {
			err = errors.New("AVPlayer 播放已结束")
			return
		}
		mode = normalizeAspectMode(mode)
		if p.aspectMode == mode {
			return
		}
		p.aspectMode = mode
		p.applyAspectModeLocked()
		p.syncMetalFXLocked()
	})
	return err
}

// applyTransformLocked 把镜像应用于独立视频容器，避免在热切画质时移动 AppKit 的宿主层。
func (p *darwinAVPlayer) applyTransformLocked() {
	if p.view == 0 || p.layer == 0 || p.videoContainer == 0 {
		return
	}
	tx := objc.ID(objc.GetClass("CATransaction"))
	avSend[struct{}](tx, "begin")
	defer avSend[struct{}](tx, "commit")
	avSend[struct{}](tx, "setDisableActions:", true)

	vb := avSend[nsRect](p.view, "bounds")
	p.lastViewBounds = vb

	// 容器承担两条视频路径的水平镜像，子层独立处理旋转。
	scaleX := 1.0
	if p.mirror {
		scaleX = -1.0
	}
	numClass := objc.ID(objc.GetClass("NSNumber"))
	strClass := objc.ID(objc.GetClass("NSString"))
	kScaleX := avSend[objc.ID](strClass, "stringWithUTF8String:", "transform.scale.x")
	kRotZ := avSend[objc.ID](strClass, "stringWithUTF8String:", "transform.rotation.z")

	avSend[struct{}](p.videoContainer, "setAnchorPoint:", nsPoint{X: 0.5, Y: 0.5})
	avSend[struct{}](p.videoContainer, "setPosition:", nsPoint{X: vb.Origin.X + vb.Size.Width/2, Y: vb.Origin.Y + vb.Size.Height/2})
	avSend[struct{}](p.videoContainer, "setBounds:", nsRect{Size: vb.Size})
	avSend[struct{}](p.videoContainer, "setValue:forKeyPath:", avSend[objc.ID](numClass, "numberWithDouble:", scaleX), kScaleX)

	// 2. AVPlayerLayer 承担顺时针旋转（90°/270° 时对调宽高 bounds 以完整填满窗口不裁边）。
	deg := normalizeVideoRotate(p.rotateDeg)
	rad := -float64(deg) * math.Pi / 180.0
	if avSend[bool](p.layer, "isGeometryFlipped") {
		rad = -rad
	}
	avSend[struct{}](p.layer, "setValue:forKeyPath:", avSend[objc.ID](numClass, "numberWithDouble:", 0.0), kRotZ)
	avSend[struct{}](p.layer, "setAnchorPoint:", nsPoint{X: 0.5, Y: 0.5})
	if deg == 90 || deg == 270 {
		avSend[struct{}](p.layer, "setAutoresizingMask:", uint32(0))
		avSend[struct{}](p.layer, "setBounds:", nsRect{Size: nsSize{Width: vb.Size.Height, Height: vb.Size.Width}})
		avSend[struct{}](p.layer, "setPosition:", nsPoint{X: vb.Size.Width / 2, Y: vb.Size.Height / 2})
	} else {
		avSend[struct{}](p.layer, "setBounds:", nsRect{Size: vb.Size})
		avSend[struct{}](p.layer, "setPosition:", nsPoint{X: vb.Size.Width / 2, Y: vb.Size.Height / 2})
		avSend[struct{}](p.layer, "setAutoresizingMask:", uint32(avLayerSizeMask))
	}
	if deg != 0 {
		avSend[struct{}](p.layer, "setValue:forKeyPath:", avSend[objc.ID](numClass, "numberWithDouble:", rad), kRotZ)
	}
}

func (p *darwinAVPlayer) setVideoTransform(rotateDeg int, mirror bool) error {
	var err error
	onAVMain(func() {
		if p.player == 0 {
			err = errors.New("AVPlayer 播放已结束")
			return
		}
		rotateDeg = normalizeVideoRotate(rotateDeg)
		if p.rotateDeg == rotateDeg && p.mirror == mirror {
			return
		}
		p.rotateDeg = rotateDeg
		p.mirror = mirror
		p.applyTransformLocked()
		p.syncMetalFXLocked()
	})
	return err
}

// ---- 逐帧前进/后退 ----

func (p *darwinAVPlayer) stepFrame(delta int) (state nativeControlState, err error) {
	onAVMain(func() {
		if p.player == 0 || p.item == 0 {
			err = errors.New("AVPlayer 播放已结束")
			return
		}
		if delta > 0 && !avSend[bool](p.item, "canStepForward") {
			err = errors.New("当前片源不支持向前逐帧")
			return
		}
		if delta < 0 && !avSend[bool](p.item, "canStepBackward") {
			err = errors.New("当前片源不支持向后逐帧")
			return
		}
		p.paused = true
		avSend[struct{}](p.player, "pause")
		avSend[struct{}](p.item, "stepByCount:", delta)
		p.controlRevision++
		state = p.controlState()
	})
	return state, err
}

// ---- 字幕延迟与外观缩放 ----

func (p *darwinAVPlayer) setSubDelay(sec float64) {
	p.subDelayMs.Store(int64(math.Round(sec * 1000)))
}

func (p *darwinAVPlayer) setSubStyle(scale float64, pos int) {
	p.subScaleBits.Store(math.Float64bits(clampFloat(scale, 0.5, 2.0, 1.0)))
	p.subPosVal.Store(int32(clampInt(pos, 0, 100)))
}

// applyRuntimeSettings 在播放中热更新 AVPlayer 的 AirPlay 开关与前置缓冲时长。
func (p *darwinAVPlayer) applyRuntimeSettings(allowAirPlay bool, forwardBufferSec int) {
	onAVMain(func() {
		if p.player != 0 {
			avSend[struct{}](p.player, "setAllowsExternalPlayback:", allowAirPlay)
		}
		if p.item != 0 {
			bufSec := 0.0
			if forwardBufferSec > 0 {
				bufSec = float64(clampInt(forwardBufferSec, 5, 300))
			}
			avSend[struct{}](p.item, "setPreferredForwardBufferDuration:", bufSec)
		}
	})
}

// ---- 原生一键截图（AVPlayerItemVideoOutput + CoreVideo） ----

func (p *darwinAVPlayer) attachVideoOutputLocked() {
	if !avExtrasRuntime.hasVideoCapture || p.item == 0 || p.videoOutput != 0 {
		return
	}
	// kCVPixelFormatType_32BGRA = 'BGRA' = 0x42475241
	fmtNum := avSend[objc.ID](objc.ID(objc.GetClass("NSNumber")), "numberWithUnsignedInt:", uint32(0x42475241))
	attrs := avSend[objc.ID](objc.ID(objc.GetClass("NSDictionary")), "dictionaryWithObject:forKey:", fmtNum, avExtrasRuntime.pixelFmtKey)
	out := avSend[objc.ID](avSend[objc.ID](objc.ID(objc.GetClass("AVPlayerItemVideoOutput")), "alloc"), "initWithPixelBufferAttributes:", attrs)
	if out == 0 {
		return
	}
	avSend[struct{}](p.item, "addOutput:", out)
	p.videoOutput = out
}

func (p *darwinAVPlayer) releaseVideoOutputLocked() {
	if p.videoOutput != 0 {
		if p.item != 0 {
			avSend[struct{}](p.item, "removeOutput:", p.videoOutput)
		}
		avSend[struct{}](p.videoOutput, "release")
		p.videoOutput = 0
	}
}

// captureFrame 仅在用户点击截图时临时挂载 32BGRA VideoOutput 抓帧并立即卸载，
// 确保平时播放始终保持 macOS 原生 10-bit EDR / 杜比视界零拷贝直通管线。
func (p *darwinAVPlayer) captureFrame() (*image.RGBA, error) {
	var attached bool
	var captureErr error
	onAVMain(func() {
		if p.player == 0 || p.item == 0 {
			captureErr = errors.New("AVPlayer 播放已结束")
			return
		}
		if p.videoOutput == 0 {
			p.attachVideoOutputLocked()
			attached = p.videoOutput != 0
		}
		if p.videoOutput == 0 {
			captureErr = errors.New("当前视频输出不支持抓帧")
		}
	})
	if captureErr != nil {
		return nil, captureErr
	}
	if attached {
		defer onAVMain(func() {
			p.releaseVideoOutputLocked()
		})
	}

	var buf uintptr
	for attempt := 0; attempt < 9; attempt++ {
		onAVMain(func() {
			if p.player == 0 || p.videoOutput == 0 {
				return
			}
			now := avSend[avTime](p.player, "currentTime")
			buf = avSend[uintptr](p.videoOutput, "copyPixelBufferForItemTime:itemTimeForDisplay:", now, uintptr(0))
		})
		if buf != 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if buf == 0 {
		return nil, errors.New("当前帧尚未解码就绪，请稍后再试")
	}
	defer avExtrasRuntime.cvFree(buf)

	if avExtrasRuntime.cvLock(buf, 1) != 0 {
		return nil, errors.New("锁定视频帧缓冲失败")
	}
	defer avExtrasRuntime.cvUnlock(buf, 1)

	w := int(avExtrasRuntime.cvWidth(buf))
	h := int(avExtrasRuntime.cvHeight(buf))
	stride := int(avExtrasRuntime.cvStride(buf))
	base := avExtrasRuntime.cvBase(buf)
	if w <= 0 || h <= 0 || stride < w*4 || base == nil {
		return nil, errors.New("视频帧尺寸无效")
	}
	src := unsafe.Slice((*byte)(base), h*stride)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srcRow := src[y*stride : y*stride+w*4]
		dstRow := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w*4; x += 4 {
			// BGRA -> RGBA（不透明视频帧 alpha 固定 255）
			dstRow[x] = srcRow[x+2]
			dstRow[x+1] = srcRow[x+1]
			dstRow[x+2] = srcRow[x]
			dstRow[x+3] = 255
		}
	}
	return img, nil
}

// ---- macOS 原生画中画（AVPictureInPictureController） ----

func (p *darwinAVPlayer) initPiPLocked() {
	if avExtrasRuntime.pipClass == 0 || p.layer == 0 || p.pipController != 0 {
		return
	}
	if !avSend[bool](objc.ID(avExtrasRuntime.pipClass), "isPictureInPictureSupported") {
		return
	}
	pip := avSend[objc.ID](avSend[objc.ID](objc.ID(avExtrasRuntime.pipClass), "alloc"), "initWithPlayerLayer:", p.layer)
	p.pipController = pip
}

func (p *darwinAVPlayer) releasePiPLocked() {
	if p.pipController != 0 {
		if avSend[bool](p.pipController, "isPictureInPictureActive") {
			avSend[struct{}](p.pipController, "stopPictureInPicture")
		}
		avSend[struct{}](p.pipController, "release")
		p.pipController = 0
	}
}

func (p *darwinAVPlayer) togglePiP() (active bool, err error) {
	onAVMain(func() {
		if p.player == 0 || p.layer == 0 {
			err = errors.New("AVPlayer 播放已结束")
			return
		}
		if p.pipController == 0 {
			p.initPiPLocked()
		}
		if p.pipController == 0 {
			err = errors.New("当前系统或片源不支持原生画中画")
			return
		}
		if avSend[bool](p.pipController, "isPictureInPictureActive") {
			avSend[struct{}](p.pipController, "stopPictureInPicture")
			active = false
			return
		}
		if !avSend[bool](p.pipController, "isPictureInPicturePossible") {
			err = errors.New("视频画面尚未就绪，暂无法开启画中画")
			return
		}
		avSend[struct{}](p.pipController, "startPictureInPicture")
		active = true
	})
	return active, err
}

func (p *darwinAVPlayer) pipActiveLocked() bool {
	if p.pipController == 0 {
		return false
	}
	return avSend[bool](p.pipController, "isPictureInPictureActive")
}

// ---- 原生多音轨选择组（AVMediaCharacteristicAudible） ----

type avAudioOptions struct {
	mu             sync.Mutex
	group          objc.ID
	closed         bool
	listed         bool
	options        []avCaptionOption
	requested      int // -1 表示未手动切过
	preferLanguage string
	startSelection *model.PlaybackTrackSelection
}

func (p *darwinAVPlayer) loadAudioGroupLocked() {
	if avExtrasRuntime.audible == 0 || p.item == 0 {
		return
	}
	asset := avSend[objc.ID](p.item, "asset")
	if asset == 0 {
		return
	}
	block := objc.NewBlock(func(_ objc.Block, group, _ objc.ID) {
		if group == 0 {
			return
		}
		avSend[struct{}](group, "retain")
		p.audioOpts.mu.Lock()
		if p.audioOpts.closed {
			p.audioOpts.mu.Unlock()
			avSend[struct{}](group, "release")
			return
		}
		p.audioOpts.group = group
		p.audioOpts.mu.Unlock()
	})
	defer block.Release()
	avSend[struct{}](asset, "loadMediaSelectionGroupForMediaCharacteristic:completionHandler:", avExtrasRuntime.audible, block)
}

func (p *darwinAVPlayer) audioGroup() objc.ID {
	p.audioOpts.mu.Lock()
	defer p.audioOpts.mu.Unlock()
	return p.audioOpts.group
}

func (p *darwinAVPlayer) listAudioOptionsLocked(group objc.ID) {
	if group == 0 || p.audioOpts.listed {
		return
	}
	p.audioOpts.listed = true
	options := avSend[objc.ID](group, "options")
	var candidates []mpvTrackItem
	bestID, bestScore := 0, 0
	for i, count := uintptr(0), avSend[uintptr](options, "count"); i < count; i++ {
		option := avSend[objc.ID](options, "objectAtIndex:", i)
		if !avSend[bool](option, "isPlayable") {
			continue
		}
		id := len(p.audioOpts.options) + 1
		title := avSend[string](avSend[objc.ID](option, "displayName"), "UTF8String")
		lang := avSend[string](avSend[objc.ID](option, "extendedLanguageTag"), "UTF8String")
		if lang == "" {
			locale := avSend[objc.ID](option, "locale")
			if locale != 0 {
				lang = avSend[string](avSend[objc.ID](locale, "languageCode"), "UTF8String")
			}
		}
		track := model.PlayerTrack{ID: id, Type: "audio", Title: title, Lang: lang}
		avSend[struct{}](option, "retain")
		p.audioOpts.options = append(p.audioOpts.options, avCaptionOption{native: option, track: track})
		candidate := mpvTrackItem{ID: id, Type: "audio", Title: title, Lang: lang}
		candidates = append(candidates, candidate)
		if score := scoreAudioTrack(candidate, p.audioOpts.preferLanguage); p.audioOpts.preferLanguage != "" && score > bestScore {
			bestID, bestScore = id, score
		}
	}
	if p.audioOpts.requested > 0 {
		_ = p.applyAudioOptionLocked(group, p.audioOpts.requested)
		return
	}
	if initial := p.audioOpts.startSelection; initial != nil && initial.Audio != nil {
		if matched := requestedTrackID(candidates, "audio", initial.Audio); matched > 0 {
			bestID = matched
		}
	}
	if bestID > 0 && len(p.audioOpts.options) > 1 {
		_ = p.applyAudioOptionLocked(group, bestID)
	}
}

func (p *darwinAVPlayer) audioSnapshotLocked() []model.PlayerTrack {
	group := p.audioGroup()
	if group == 0 {
		return nil
	}
	p.listAudioOptionsLocked(group)
	if len(p.audioOpts.options) == 0 {
		return nil
	}
	selection := avSend[objc.ID](p.item, "currentMediaSelection")
	selected := avSend[objc.ID](selection, "selectedMediaOptionInMediaSelectionGroup:", group)
	tracks := make([]model.PlayerTrack, 0, len(p.audioOpts.options))
	for _, entry := range p.audioOpts.options {
		track := entry.track
		track.Selected = selected != 0 && avSend[bool](entry.native, "isEqual:", selected)
		tracks = append(tracks, track)
	}
	return tracks
}

func (p *darwinAVPlayer) applyAudioOptionLocked(group objc.ID, id int) error {
	if group == 0 || id <= 0 || id > len(p.audioOpts.options) {
		return errors.New("音轨已失效")
	}
	avSend[struct{}](p.item, "selectMediaOption:inMediaSelectionGroup:", p.audioOpts.options[id-1].native, group)
	return nil
}

func (p *darwinAVPlayer) selectAudio(id int) (choice *model.PlaybackTrackChoice, err error) {
	onAVMain(func() {
		if p.player == 0 || p.item == 0 {
			err = errors.New("AVPlayer 播放已结束")
			return
		}
		group := p.audioGroup()
		p.listAudioOptionsLocked(group)
		if id <= 0 || id > len(p.audioOpts.options) {
			err = errors.New("未找到指定音轨")
			return
		}
		p.audioOpts.requested = id
		if err = p.applyAudioOptionLocked(group, id); err != nil {
			return
		}
		t := p.audioOpts.options[id-1].track
		choice = &model.PlaybackTrackChoice{
			Track:   model.MediaTrack{Type: "audio", Title: t.Title, Language: t.Lang, Codec: t.Codec},
			Ordinal: id - 1,
		}
	})
	return choice, err
}

func (p *darwinAVPlayer) closeAudioGroupLocked() {
	p.audioOpts.mu.Lock()
	group := p.audioOpts.group
	p.audioOpts.group, p.audioOpts.closed = 0, true
	p.audioOpts.mu.Unlock()
	for _, entry := range p.audioOpts.options {
		avSend[struct{}](entry.native, "release")
	}
	p.audioOpts.options = nil
	if group != 0 {
		avSend[struct{}](group, "release")
	}
}

// ---- 原生实时统计信息（编码、帧率、音频规格、色彩/EDR、码率） ----

func fourCCToString(code uint32) string {
	b := [4]byte{byte(code >> 24), byte(code >> 16), byte(code >> 8), byte(code)}
	return strings.TrimSpace(string(b[:]))
}

func formatAVCodecName(fourCC string) string {
	switch strings.ToLower(fourCC) {
	case "dvh1", "dvhe":
		return "Dolby Vision / HEVC (VideoToolbox)"
	case "dvav", "dva1":
		return "Dolby Vision / H.264 (VideoToolbox)"
	case "dav1":
		return "Dolby Vision / AV1 (VideoToolbox)"
	case "hvc1", "hev1":
		return "HEVC (VideoToolbox)"
	case "avc1", "avc3":
		return "H.264 (VideoToolbox)"
	case "av01":
		return "AV1 (VideoToolbox)"
	case "vp09":
		return "VP9"
	case "mp4v":
		return "MPEG-4"
	default:
		if fourCC != "" {
			return strings.ToUpper(fourCC)
		}
		return ""
	}
}

func isDolbyVisionFourCC(fourCC string) bool {
	switch strings.ToLower(fourCC) {
	case "dvh1", "dvhe", "dvav", "dva1", "dav1":
		return true
	default:
		return false
	}
}

// avFormatBitDepth 从 CoreMedia 暴露的样本描述配置盒提取位深，供直放视频使用。
func avFormatBitDepth(desc uintptr) int {
	if avExtrasRuntime.extAtomsKey == 0 || desc == 0 {
		return 0
	}
	atoms := avExtrasRuntime.cmExtension(desc, avExtrasRuntime.extAtomsKey)
	if atoms == 0 {
		return 0
	}
	for _, key := range []string{"hvcC", "av1C", "avcC"} {
		name := avSend[objc.ID](objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", key)
		config := avSend[objc.ID](atoms, "objectForKey:", name)
		if config != 0 {
			length := min(avSend[uintptr](config, "length"), 23)
			if ptr := avSend[unsafe.Pointer](config, "bytes"); ptr != nil {
				return codedVideoBitDepth(key, unsafe.Slice((*byte)(ptr), length))
			}
		}
	}
	return 0
}

// hasDolbyVisionExtAtom 检查 CMFormatDescription 扩展盒中是否存在 dvcC / dvvC 杜比视界配置盒。
func hasDolbyVisionExtAtom(desc uintptr) bool {
	if !avExtrasRuntime.hasCoreMedia || avExtrasRuntime.extAtomsKey == 0 || desc == 0 {
		return false
	}
	atoms := avExtrasRuntime.cmExtension(desc, avExtrasRuntime.extAtomsKey)
	if atoms == 0 {
		return false
	}
	for _, key := range []string{"dvcC", "dvvC"} {
		nsKey := avSend[objc.ID](objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", key)
		if nsKey != 0 && avSend[objc.ID](atoms, "objectForKey:", nsKey) != 0 {
			return true
		}
	}
	return false
}

func formatAVAudioCodec(fourCC string) string {
	switch strings.ToLower(fourCC) {
	case "aac", "aach", "aacp":
		return "AAC"
	case "alac":
		return "ALAC"
	case "ac-3":
		return "AC-3"
	case "ec-3":
		return "E-AC-3"
	case "flac":
		return "FLAC"
	case "opus":
		return "Opus"
	case "lpcm":
		return "PCM"
	case ".mp3":
		return "MP3"
	default:
		return strings.ToUpper(fourCC)
	}
}

func formatAVChannelLayout(ch uint32) string {
	switch ch {
	case 1:
		return "Mono"
	case 2:
		return "2.0"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	default:
		if ch > 0 {
			return fmt.Sprintf("%dch", ch)
		}
		return ""
	}
}

func normalizeAVColorTag(raw string) string {
	raw = strings.TrimSpace(raw)
	switch {
	case strings.Contains(raw, "ITU_R_2020"):
		return "BT.2020"
	case strings.Contains(raw, "ITU_R_709"):
		return "BT.709"
	case strings.Contains(raw, "P3_D65"):
		return "Display P3"
	case strings.Contains(raw, "SMPTE_ST_2084_PQ"):
		return "PQ"
	case strings.Contains(raw, "ITU_R_2100_HLG"):
		return "HLG"
	case strings.Contains(raw, "SMPTE_C"):
		return "SMPTE-C"
	default:
		return ""
	}
}

func (p *darwinAVPlayer) sampleMediaStatsLocked() nativeMediaStats {
	now := time.Now()
	p.sampleAccessMetricsLocked(now)
	if !p.statsSampledAt.IsZero() && now.Sub(p.statsSampledAt) < 3*time.Second && p.cachedStats.videoCodec != "" {
		stats := p.cachedStats
		stats.videoBitrate, stats.accessMetrics = p.accessBitrate, p.accessMetrics
		return stats
	}
	var stats nativeMediaStats
	var isHDR, isSDR bool
	var bitDepth int
	if avExtrasRuntime.hasCoreMedia && p.item != 0 {
		asset := avSend[objc.ID](p.item, "asset")
		if asset != 0 {
			if avExtrasRuntime.mediaTypeVideo != 0 {
				vTracks := avSend[objc.ID](asset, "tracksWithMediaType:", avExtrasRuntime.mediaTypeVideo)
				if vTracks != 0 && avSend[uintptr](vTracks, "count") > 0 {
					tr := avSend[objc.ID](vTracks, "objectAtIndex:", uintptr(0))
					if fps := avSend[float32](tr, "nominalFrameRate"); fps > 0 && !math.IsNaN(float64(fps)) {
						stats.fps = float64(fps)
					}
					descs := avSend[objc.ID](tr, "formatDescriptions")
					if descs != 0 && avSend[uintptr](descs, "count") > 0 {
						desc := uintptr(avSend[objc.ID](descs, "objectAtIndex:", uintptr(0)))
						fourCC := fourCCToString(avExtrasRuntime.cmSubType(desc))
						bitDepth = avFormatBitDepth(desc)
						isDV := isDolbyVisionFourCC(fourCC) || hasDolbyVisionExtAtom(desc)
						stats.videoCodec = formatAVCodecName(fourCC)
						if isDV && !strings.Contains(stats.videoCodec, "Dolby Vision") && stats.videoCodec != "" {
							stats.videoCodec = "Dolby Vision / " + stats.videoCodec
						}

						var parts []string
						isHDR = isDV
						if isDV {
							parts = append(parts, "Dolby Vision")
						}
						if avExtrasRuntime.colorPrimaries != 0 {
							if v := avExtrasRuntime.cmExtension(desc, avExtrasRuntime.colorPrimaries); v != 0 {
								if tag := normalizeAVColorTag(avSend[string](v, "UTF8String")); tag != "" {
									parts = append(parts, tag)
								}
							}
						}
						if avExtrasRuntime.transferFunc != 0 {
							if v := avExtrasRuntime.cmExtension(desc, avExtrasRuntime.transferFunc); v != 0 {
								if tag := normalizeAVColorTag(avSend[string](v, "UTF8String")); tag != "" {
									parts = append(parts, tag)
									isHDR = isHDR || tag == "PQ" || tag == "HLG"
									isSDR = tag == "BT.709" || tag == "SMPTE-C"
								}
							}
						}
						if len(parts) > 0 {
							stats.colorInfo = strings.Join(parts, " · ")
						}
					}
				}
			}
			if avExtrasRuntime.mediaTypeAudio != 0 {
				aTracks := avSend[objc.ID](asset, "tracksWithMediaType:", avExtrasRuntime.mediaTypeAudio)
				if aTracks != 0 && avSend[uintptr](aTracks, "count") > 0 {
					tr := avSend[objc.ID](aTracks, "objectAtIndex:", uintptr(0))
					descs := avSend[objc.ID](tr, "formatDescriptions")
					if descs != 0 && avSend[uintptr](descs, "count") > 0 {
						desc := uintptr(avSend[objc.ID](descs, "objectAtIndex:", uintptr(0)))
						if asbd := avExtrasRuntime.cmAudioASBD(desc); asbd != nil {
							var aParts []string
							if codec := formatAVAudioCodec(fourCCToString(asbd.formatID)); codec != "" {
								aParts = append(aParts, codec)
							}
							if ch := formatAVChannelLayout(asbd.channelsPerFrame); ch != "" {
								aParts = append(aParts, ch)
							}
							if asbd.sampleRate > 0 {
								aParts = append(aParts, fmt.Sprintf("%.1f kHz", asbd.sampleRate/1000))
							}
							stats.audioInfo = strings.Join(aParts, " · ")
						}
					}
				}
			}
		}
	}
	// HLS 可能暂未暴露视频轨道描述。SDR 转码和屏幕状态仍可独立判断。
	if timeline := p.streamTimeline; timeline != nil {
		// 轨道描述缺失时，初始化分片的 PQ/HLG 信令仍参与屏幕输出判断。
		isHDR = isHDR || timeline.videoRange == "PQ" || timeline.videoRange == "HLG"
		if bitDepth == 0 {
			bitDepth = timeline.bitDepth
			if bitDepth == 0 && timeline.sdrMultiAudio {
				// SDR 转码固定使用 p010le，配置盒暂未返回时保留已知位深。
				bitDepth = 10
			}
		}
		if stats.fps <= 0 {
			stats.fps = timeline.fps
		}
		if stats.videoCodec == "" {
			stats.videoCodec = formatAVCodecName(timeline.videoCodec)
		}
		if stats.colorInfo == "" {
			stats.colorInfo = timeline.colorInfo
			if timeline.sdrMultiAudio && stats.colorInfo == "" {
				stats.colorInfo = "BT.709 · SDR"
			}
		}
	}
	if bitDepth > 0 {
		if stats.colorInfo == "" {
			stats.colorInfo = fmt.Sprintf("%d-bit", bitDepth)
		} else {
			stats.colorInfo += fmt.Sprintf(" · %d-bit", bitDepth)
		}
	}
	stats.displayOutput = p.detectDisplayOutputLocked(isHDR, isSDR)
	stats.videoBitrate, stats.accessMetrics = p.accessBitrate, p.accessMetrics
	p.cachedStats = stats
	p.statsSampledAt = now
	return stats
}

// detectDisplayOutputLocked 按视频传输曲线和窗口所在屏幕的 EDR 余量判断当前显示范围。
func (p *darwinAVPlayer) detectDisplayOutputLocked(isHDR, isSDR bool) string {
	if p.streamTimeline != nil && p.streamTimeline.sdrMultiAudio {
		return "sdr"
	}
	if isSDR && !isHDR {
		return "sdr"
	}
	if p.window == 0 {
		return ""
	}
	screen := avSend[objc.ID](p.window, "screen")
	if screen == 0 {
		return ""
	}
	headroom := avSend[float64](screen, "maximumExtendedDynamicRangeColorComponentValue")
	switch {
	case isHDR && headroom > 1:
		return "hdr-edr"
	case headroom == 1:
		return "sdr"
	default:
		return ""
	}
}

// sampleAccessMetricsLocked 每秒读取一次访问日志，保留未知值并避免重复查询。
func (p *darwinAVPlayer) sampleAccessMetricsLocked(now time.Time) {
	if p.item == 0 || now.Sub(p.accessMetricsAt) < time.Second {
		return
	}
	p.accessMetricsAt = now
	log := avSend[objc.ID](p.item, "accessLog")
	if log == 0 {
		return
	}
	events := avSend[objc.ID](log, "events")
	count := avSend[uintptr](events, "count")
	if count == 0 {
		return
	}
	event := avSend[objc.ID](events, "objectAtIndex:", count-1)
	if event == 0 {
		return
	}
	readBitrate := func(selector string) float64 {
		if bitrate := avSend[float64](event, selector); bitrate > 0 && !math.IsInf(bitrate, 0) {
			return bitrate
		}
		return 0
	}

	metrics := model.AVPlayerPlaybackMetrics{
		AverageVideoBitrate: readBitrate("averageVideoBitrate"),
		AverageAudioBitrate: readBitrate("averageAudioBitrate"),
	}
	if dropped := avSend[int](event, "numberOfDroppedVideoFrames"); dropped >= 0 {
		metrics.DroppedFrames = &dropped
	}
	if stalls := avSend[int](event, "numberOfStalls"); stalls >= 0 {
		metrics.Stalls = &stalls
	}
	p.accessMetrics = metrics
	// 总码率可用时优先使用总码率，避免将音频码率重复计入。
	p.accessBitrate = readBitrate("indicatedAverageBitrate")
	if p.accessBitrate == 0 {
		p.accessBitrate = readBitrate("indicatedBitrate")
	}
	if p.accessBitrate == 0 {
		p.accessBitrate = metrics.AverageVideoBitrate + metrics.AverageAudioBitrate
	}
}

// ---- 原生 MP4/MOV 章节读取 ----

func (p *darwinAVPlayer) readAssetChaptersLocked() []model.PlayerChapter {
	if p.chaptersLoaded || p.item == 0 || p.streamTimeline != nil {
		return p.cachedChapters
	}
	asset := avSend[objc.ID](p.item, "asset")
	if asset == 0 {
		return nil
	}
	locales := avSend[objc.ID](asset, "availableChapterLocales")
	if locales == 0 || avSend[uintptr](locales, "count") == 0 {
		p.chaptersLoaded = true
		return nil
	}
	locale := avSend[objc.ID](locales, "objectAtIndex:", uintptr(0))
	groups := avSend[objc.ID](asset, "chapterMetadataGroupsWithTitleLocale:containingItemsWithCommonKeys:", locale, objc.ID(0))
	p.chaptersLoaded = true
	if groups == 0 {
		return nil
	}
	count := avSend[uintptr](groups, "count")
	chapters := make([]model.PlayerChapter, 0, count)
	for i := uintptr(0); i < count; i++ {
		grp := avSend[objc.ID](groups, "objectAtIndex:", i)
		if grp == 0 {
			continue
		}
		span := avSend[avTimeRange](grp, "timeRange")
		startSec := span.start.seconds()
		title := ""
		items := avSend[objc.ID](grp, "items")
		if items != 0 {
			for j, ic := uintptr(0), avSend[uintptr](items, "count"); j < ic; j++ {
				item := avSend[objc.ID](items, "objectAtIndex:", j)
				if item == 0 {
					continue
				}
				if sv := avSend[objc.ID](item, "stringValue"); sv != 0 {
					if s := strings.TrimSpace(avSend[string](sv, "UTF8String")); s != "" {
						title = s
						break
					}
				}
			}
		}
		if title == "" {
			title = fmt.Sprintf("第 %d 章", len(chapters)+1)
		}
		chapters = append(chapters, model.PlayerChapter{Title: title, Time: startSec})
	}
	p.cachedChapters = chapters
	return chapters
}
