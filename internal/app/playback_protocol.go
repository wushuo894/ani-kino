package app

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/source/emby"
)

// sendPlaybackReport 保留各媒体服务器的生命周期协议及兼容回退。
func (a *App) sendPlaybackReport(ctx context.Context, src model.MediaSource, reporter source.PlaybackReporter, report playbackReport) error {
	h := report.pending.History
	session := report.pending.SessionID
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		// 待传进度按分卷条目去重，只有向服务器发送时才拼入媒体源 ID。
		target := emby.PlaybackTarget(h.EpisodeID, report.pending.MediaSourceID)
		if report.pending.Transcoded {
			ctx = emby.WithTranscodedPlaybackReport(ctx)
		}
		switch {
		case report.stop:
			return a.emby.ReportPlaybackEnd(ctx, src, target, session, h.PositionSec, h.Completed, report.pending.Failed)
		case report.event == "start":
			return a.emby.ReportPlaybackStart(ctx, src, target, session, h.PositionSec)
		default:
			return a.emby.ReportPlaybackState(ctx, src, target, session, h.PositionSec, report.paused, report.event)
		}
	case model.SourcePlex:
		state := "playing"
		if report.paused {
			state = "paused"
		}
		if report.stop {
			state = "stopped"
		}
		timelineCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := a.plex.ReportTimeline(timelineCtx, src, h.EpisodeID, session, h.PositionSec, h.DurationSec, state)
		cancel()
		if report.stop {
			progressErr := a.plex.ReportProgress(ctx, src, h.EpisodeID, h.PositionSec, h.DurationSec, h.Completed)
			if progressErr == nil {
				return nil
			}
			return errors.Join(err, progressErr)
		}
		if err != nil {
			return a.plex.ReportPositionState(ctx, src, h.EpisodeID, h.PositionSec, state)
		}
		return nil
	default:
		if report.event == "start" {
			return nil
		}
		if report.stop {
			return reporter.ReportStopped(ctx, src, h.EpisodeID, h.PositionSec, h.DurationSec, h.Completed)
		}
		if stateful, ok := reporter.(interface {
			ReportPlaybackState(context.Context, model.MediaSource, string, float64, float64, bool, string) error
		}); ok {
			state := "playing"
			if report.paused {
				state = "paused"
			}
			return stateful.ReportPlaybackState(ctx, src, h.EpisodeID, h.PositionSec, h.DurationSec, false, state)
		}
		return reporter.ReportProgress(ctx, src, h.EpisodeID, h.PositionSec, h.DurationSec, false)
	}
}

// readPlaybackBookmark 优先读取单集服务端记录。插件通过专用方法提供比对依据。
func (a *App) readPlaybackBookmark(ctx context.Context, src model.MediaSource, itemID, episodeID string) (model.PlaybackBookmark, error) {
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		return a.emby.GetPlaybackBookmark(ctx, src, episodeID)
	case model.SourcePlex:
		return a.plex.GetPlaybackBookmark(ctx, src, episodeID)
	}
	reporter := a.playbackReporter(src)
	if reader, ok := reporter.(interface {
		ReadPlaybackBookmark(context.Context, model.MediaSource, string, string) (model.PlaybackBookmark, error)
	}); ok {
		return reader.ReadPlaybackBookmark(ctx, src, itemID, episodeID)
	}
	return model.PlaybackBookmark{}, errors.New("播放源未提供单集服务端进度")
}

// samePlaybackBookmark 同时比较服务器时间、位置和已看状态，识别回退进度及手工取消已看。
func samePlaybackBookmark(base *model.PlaybackBookmark, remote model.PlaybackBookmark) bool {
	return base != nil && base.UpdatedAt == remote.UpdatedAt && base.Played == remote.Played &&
		math.Abs(base.PositionSec-remote.PositionSec) < 0.01
}
