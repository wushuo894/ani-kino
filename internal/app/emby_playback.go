package app

import (
	"context"
	"errors"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source/emby"
)

// embyPlaybackBitrate 优先遵守设备选择的上限，自动恢复时只尝试一个比原画低的档位。
func embyPlaybackBitrate(cfg model.AppSettings, episode model.EpisodeItem, fallback bool) int64 {
	const mbps = 1_000_000
	cap := int64(max(0, min(cfg.EmbyMaxBitrateMbps, 120))) * mbps
	if !fallback {
		if episode.Bitrate > 0 && episode.Bitrate <= cap {
			return 0
		}
		return cap
	}
	rate := int64(6 * mbps)
	if episode.Bitrate > 0 {
		rate = min(rate, episode.Bitrate/2)
	}
	if cap > 0 {
		rate = min(rate, cap)
	}
	return max(0, rate)
}

// openEmbyPlaybackStream 协商当前媒体版本的降码率流，并经同一播放代理访问其清单和分片。
func (a *App) openEmbyPlaybackStream(src model.MediaSource, episode model.EpisodeItem, selection *model.PlaybackTrackSelection, bitrate int64) (emby.TranscodedPlayback, error) {
	if a.stream == nil {
		return emby.TranscodedPlayback{}, errors.New("Emby 转码流代理尚未就绪")
	}
	var audioIndex *int
	if selection != nil && selection.Audio != nil {
		audioIndex = selection.Audio.Track.SourceIndex
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	playback, err := a.emby.OpenTranscodedPlayback(ctx, src, emby.PlaybackTarget(episode.ID, episode.EmbyMediaSourceID), bitrate, audioIndex)
	if err != nil {
		return playback, err
	}
	playback.URL = a.stream.RegisterRangeProxyWithHeaders(playback.URL, 1, src, playback.Headers)
	return playback, nil
}
