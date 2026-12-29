package player

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/wushuo894/ani-kino/internal/model"
)

type captionHandoff struct {
	token   <-chan struct{}
	visible bool
	status  string
	match   *model.DanmakuMatchInfo
	rotate  int
	mirror  bool
	seekSeq uint64
}

// seekNativeMKVLive 在 MKV 流式转封装跳转超出已生成分片范围时，
// 保持 AVPlayer 内核不变，立即暂停旧画面并从目标时间点重建分片会话。
func (m *Manager) seekNativeMKVLive(active *nativePlayback, target float64, relative bool) error {
	return m.relaunchNativeSession(active, target, relative, nil)
}

// switchNativeMKVAudio 在 AVPlayer 播放 MKV 时切换到目标音轨：
// HLS 多音频变体组与完整多音轨 MP4 都使用 AVPlayer 原生音轨组切换；
// 否则（如超多配音轨按需单轨映射）回退同内核重定位保留进度与弹幕状态。
func (m *Manager) switchNativeMKVAudio(active *nativePlayback, trackID int) (*model.PlaybackTrackChoice, error) {
	m.mu.Lock()
	if m.activeNative != active || trackID <= 0 || trackID > len(active.mkvAudioTracks) {
		m.mu.Unlock()
		return nil, errors.New("未找到指定音轨")
	}
	t := active.mkvAudioTracks[trackID-1]
	pos := active.state.position
	multiAudioMP4 := active.files.multiAudioMP4
	multiAudio := multiAudioMP4 || active.files.live != nil && active.files.live.multiAudio
	m.mu.Unlock()

	choice := &model.PlaybackTrackChoice{
		Track:   model.MediaTrack{Type: "audio", Title: t.Title, Language: t.Lang, Codec: t.Codec},
		Ordinal: trackID - 1,
	}
	if multiAudio {
		_, err := active.driver.selectAudio(trackID)
		if err == nil {
			m.mu.Lock()
			if m.activeNative == active && trackID <= len(active.mkvAudioTracks) {
				for i := range active.mkvAudioTracks {
					active.mkvAudioTracks[i].Selected = (i == trackID-1)
				}
				if m.activeReq.TrackSelection == nil {
					m.activeReq.TrackSelection = &model.PlaybackTrackSelection{EpisodeID: m.activeReq.EpisodeID}
				}
				m.activeReq.TrackSelection.Audio = choice
			}
			m.mu.Unlock()
			return choice, nil
		}
		// 完整 MP4 已含全部音轨，音轨组暂不可用时无需重新封装整个文件。
		if multiAudioMP4 {
			return nil, err
		}
	}
	if err := m.relaunchNativeSession(active, pos, false, choice); err != nil {
		return nil, err
	}
	return choice, nil
}

// relaunchNativeSession 用最新目标重建 AVPlayer，连续相对跳转在同一把锁内累计。
func (m *Manager) relaunchNativeSession(active *nativePlayback, target float64, relative bool, audioChoice *model.PlaybackTrackChoice) error {
	// 立即更新跳转序号与目标进度；若已有上一次未完成的重定位，立刻取消以便本次操作抢占。
	m.mu.Lock()
	if m.session != m.activeReq.Session ||
		(m.pendingSeekNative != active && (m.activeNative != active || m.stoppedManually)) {
		m.mu.Unlock()
		return context.Canceled
	}
	firstSeek := !m.hasPendingSeek
	m.pendingSeekSeq++
	mySeq := m.pendingSeekSeq
	state := active.state
	if relative {
		if firstSeek {
			target += state.position
		} else {
			target += m.pendingSeekTarget
		}
	}
	if state.duration > 1 && target > state.duration-1 {
		target = state.duration - 1
	}
	if target < 0 {
		target = 0
	}
	if firstSeek {
		m.pendingSeekPaused = state.paused
	}
	m.hasPendingSeek = true
	m.pendingSeekNative = active
	m.pendingSeekTarget = target
	m.pendingSeekDuration = state.duration
	cancelPrev := m.cancelStarting
	m.mu.Unlock()

	// 第一时间暂停旧播放器，杜绝新分片准备期间旧画面与音频继续播放。
	if firstSeek && !state.paused {
		_, _ = active.driver.control(nativeSetPaused, 1)
	}
	if !firstSeek && cancelPrev != nil {
		cancelPrev()
	}

	m.playMu.Lock()
	defer m.playMu.Unlock()

	m.mu.Lock()
	req := m.activeReq
	if m.pendingSeekNative != active || m.session != req.Session || m.pendingSeekSeq != mySeq {
		m.mu.Unlock()
		return context.Canceled
	}
	state = active.state
	restorePaused := m.pendingSeekPaused
	// 重建沿用当前会话的画质和字幕样式，避免回退到开播时的值。
	video, sub := m.currentVideoOpts, m.currentSubOpts
	req.Settings.AVMetalFXUpscale = video.AVMetalFXUpscale
	req.Settings.AspectMode = video.AspectMode
	req.Settings.VideoBrightness, req.Settings.VideoContrast = video.VideoBrightness, video.VideoContrast
	req.Settings.VideoSaturation, req.Settings.VideoGamma = video.VideoSaturation, video.VideoGamma
	req.Settings.SubScale, req.Settings.SubPos = sub.SubScale, sub.SubPos

	// 保留当前字幕选择及已有/新指定的音轨选择。
	var prevAudio *model.PlaybackTrackChoice
	if req.TrackSelection != nil {
		prevAudio = req.TrackSelection.Audio
	}
	if audioChoice != nil {
		prevAudio = audioChoice
	}
	source, choice := active.captions.handoffSelection()
	selection := &model.PlaybackTrackSelection{EpisodeID: req.EpisodeID, Audio: prevAudio}
	req.startSubtitle = ""
	if choice != nil {
		selection.Subtitle = choice
	} else if source != "" {
		req.startSubtitle = source
		hasSub := false
		for _, sub := range req.Subtitles {
			if subtitleSource(sub) == source {
				hasSub = true
				break
			}
		}
		if !hasSub {
			subtitle := active.captions.sources[active.captions.selected-firstOverlayCaptionID]
			req.Subtitles = append(append([]model.SubtitleTrack(nil), req.Subtitles...), subtitle)
		}
		selection.Subtitle = &model.PlaybackTrackChoice{
			Track: model.MediaTrack{Type: "subtitle", External: true, Title: filepath.Base(source)},
		}
	} else if req.TrackSelection != nil {
		selection.Subtitle = req.TrackSelection.Subtitle
		selection.SubtitlesOff = req.TrackSelection.SubtitlesOff
	}
	if selection.Audio != nil || selection.Subtitle != nil || selection.SubtitlesOff {
		req.TrackSelection = selection
	} else {
		req.TrackSelection = nil
	}

	req.captionHandoff = &captionHandoff{
		token: m.playbackTokenLocked(), visible: m.danmakuVisible,
		status: m.danmakuStatus, match: cloneDanmakuMatch(m.danmakuMatch),
		rotate: video.VideoRotate, mirror: video.VideoMirror,
		seekSeq: mySeq,
	}
	req.DanmakuCount, req.DanmakuVersion = m.danmakuCount, m.danmakuVersion
	req.Markers = append([]model.EpisodeMarker(nil), m.currentMarkers...)
	active.handoff = true
	m.transitioning = true
	m.mu.Unlock()

	req.StartSec = target
	req.startPaused = restorePaused
	req.Settings.PlaybackEngine = model.PlaybackEngineAVPlayer
	req.Settings.LastVolume, req.Settings.LastMuted, req.Settings.RememberVolume = state.volume, state.muted, true
	req.Settings.DefaultSpeed = state.speed
	req.OnStarted = nil

	if err := m.playLocked(req); err != nil {
		m.mu.Lock()
		superseded := m.pendingSeekSeq != mySeq || m.session != req.Session
		stopped := active.handoffFinished
		if !superseded {
			if m.session == req.Session {
				m.transitioning = false
			}
			m.hasPendingSeek = false
			m.pendingSeekNative = nil
			active.handoff = false
		}
		m.mu.Unlock()
		if !superseded {
			if stopped && req.OnFinished != nil {
				req.OnFinished(state.position, state.duration, false, false)
			} else if !stopped && !restorePaused {
				_, _ = active.driver.control(nativeSetPaused, 0)
			}
		}
		return err
	}
	return nil
}
