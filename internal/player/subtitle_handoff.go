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
}

// switchToMPVForCaption 在 AVPlayer 无法渲染手动加载的字幕时，从原位置迁移到 libmpv。
// 继续使用当前播放进度回调和弹幕数据，下一次起播仍以用户保存的内核为准。
func (m *Manager) switchToMPVForCaption(active *nativePlayback, source string) error {
	return m.switchFromNative(active, source, nil, nil)
}

// switchToMPVForEmbeddedCaption 通过原始流索引在 libmpv 中选择内封字幕。
func (m *Manager) switchToMPVForEmbeddedCaption(active *nativePlayback, sub model.SubtitleTrack) error {
	choice := &model.PlaybackTrackChoice{Track: model.MediaTrack{
		Type: "subtitle", Title: sub.Title, Language: sub.Language, Codec: sub.Format, SourceIndex: sub.SourceIndex,
	}}
	return m.switchFromNative(active, "", choice, nil)
}

// switchFromNative 在字幕或分片范围需要时移交同一个播放会话，保留弹幕和进度回调。
func (m *Manager) switchFromNative(active *nativePlayback, source string, choice *model.PlaybackTrackChoice, seekTo *float64) error {
	m.playMu.Lock()
	defer m.playMu.Unlock()
	m.mu.Lock()
	req := m.activeReq
	if m.activeNative != active || m.stoppedManually || m.session != req.Session || m.transitioning {
		m.mu.Unlock()
		return context.Canceled
	}
	m.mu.Unlock()
	if m.discoverLibmpv(req.Settings.LibmpvPath) == "" {
		if seekTo != nil {
			return errors.New("目标位置的 MKV 分片尚未就绪，请稍后跳转或安装 libmpv")
		}
		return errors.New("此字幕需要 libmpv，请在「内核与画质」安装 libmpv")
	}

	m.mu.Lock()
	if m.activeNative != active || m.stoppedManually || m.session != req.Session || m.transitioning {
		m.mu.Unlock()
		return context.Canceled
	}
	state := active.state
	if seekTo != nil {
		source, choice = active.captions.handoffSelection()
		if source != "" || choice != nil {
			req.TrackSelection = nil
		} else if active.captions.manualSelection {
			req.TrackSelection = &model.PlaybackTrackSelection{EpisodeID: req.EpisodeID, SubtitlesOff: true}
		}
	} else {
		req.TrackSelection = nil
	}
	req.captionHandoff = &captionHandoff{
		token: m.playbackTokenLocked(), visible: m.danmakuVisible,
		status: m.danmakuStatus, match: cloneDanmakuMatch(m.danmakuMatch),
	}
	req.DanmakuCount, req.DanmakuVersion = m.danmakuCount, m.danmakuVersion
	req.Markers = append([]model.EpisodeMarker(nil), m.currentMarkers...)
	active.handoff = true
	m.transitioning = true
	m.mu.Unlock()

	req.StartSec, req.startPaused = state.position, state.paused
	if seekTo != nil {
		req.StartSec = *seekTo
	}
	req.Settings.PlaybackEngine = model.PlaybackEngineMPV
	req.Settings.LastVolume, req.Settings.LastMuted, req.Settings.RememberVolume = state.volume, state.muted, true
	req.Settings.DefaultSpeed = state.speed
	req.OnStarted = nil
	if choice != nil {
		req.TrackSelection = &model.PlaybackTrackSelection{EpisodeID: req.EpisodeID, Subtitle: choice}
	}
	if source != "" {
		req.startSubtitle = source
		req.Subtitles = append(append([]model.SubtitleTrack(nil), req.Subtitles...), model.SubtitleTrack{
			URL: source, Title: filepath.Base(source),
		})
	}
	if err := m.playLocked(req); err != nil {
		m.mu.Lock()
		if m.session == req.Session {
			m.transitioning = false
		}
		active.handoff = false
		stopped := active.handoffFinished
		m.mu.Unlock()
		if stopped && req.OnFinished != nil {
			req.OnFinished(state.position, state.duration, false, false)
		}
		return err
	}
	return nil
}
