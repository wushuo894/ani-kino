package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/macisland"
	"github.com/wushuo894/ani-kino/internal/model"
)

type nowPlayingMeta struct {
	active       bool
	title        string
	artist       string
	album        string
	sourceID     string
	itemID       string
	prevEpID     string
	nextEpID     string
	presetID     string
	artworkKey   string
	artworkBytes []byte
}

// initMacIsland 初始化跨平台原生系统媒体中心（macOS 灵动岛/控制中心、Windows SMTC、Linux MPRIS2）。
func (a *App) initMacIsland() {
	macisland.SetWindowHandle(a.mainWindowHandle())
	macisland.InitNowPlaying(macisland.RemoteHandlers{
		OnPlay: func() {
			if a.player != nil && a.player.GetPlaybackState().Active {
				_ = a.player.SetProperty("pause", "no")
				a.syncNowPlayingState(true)
			}
		},
		OnPause: func() {
			if a.player != nil && a.player.GetPlaybackState().Active {
				_ = a.player.SetProperty("pause", "yes")
				a.syncNowPlayingState(true)
			}
		},
		OnTogglePause: func() {
			if a.player != nil && a.player.GetPlaybackState().Active {
				_ = a.PlayerTogglePause()
			}
		},
		OnStop: func() {
			a.StopPlayback()
		},
		OnNext: func() {
			a.npMu.Lock()
			srcID, itemID, nextID, presetID := a.npMeta.sourceID, a.npMeta.itemID, a.npMeta.nextEpID, a.npMeta.presetID
			a.npMu.Unlock()
			if srcID != "" && itemID != "" && nextID != "" {
				if err := a.PlayEpisode(srcID, itemID, nextID, presetID); err != nil {
					log.Printf("[AniKino][macOS] 系统媒体中心切换下一集失败：%v", err)
				}
			}
		},
		OnPrevious: func() {
			a.npMu.Lock()
			srcID, itemID, prevID, presetID := a.npMeta.sourceID, a.npMeta.itemID, a.npMeta.prevEpID, a.npMeta.presetID
			a.npMu.Unlock()
			if srcID != "" && itemID != "" && prevID != "" {
				if err := a.PlayEpisode(srcID, itemID, prevID, presetID); err != nil {
					log.Printf("[AniKino][macOS] 系统媒体中心切换上一集失败：%v", err)
				}
			}
		},
		OnSeek: func(positionSec float64) {
			if a.player != nil && a.player.GetPlaybackState().Active {
				_ = a.PlayerSeek(positionSec)
			}
		},
		OnSkipForward: func(intervalSec float64) {
			if a.player != nil && a.player.GetPlaybackState().Active {
				_ = a.PlayerSeekRelative(intervalSec)
			}
		},
		OnSkipBackward: func(intervalSec float64) {
			if a.player != nil && a.player.GetPlaybackState().Active {
				_ = a.PlayerSeekRelative(-intervalSec)
			}
		},
		OnRaise: func() {
			a.showMainWindow()
		},
	})
}

// setNowPlayingMeta 记录当前播放的剧集/影片元数据并立即同步到系统媒体中心，同时异步加载封面图。
func (a *App) setNowPlayingMeta(title, artist, album, artworkSource, sourceID, itemID, prevEpID, nextEpID, presetID string) {
	a.npMu.Lock()
	reuseArtwork := artworkSource != "" && artworkSource == a.npMeta.artworkKey && len(a.npMeta.artworkBytes) > 0
	var cachedBytes []byte
	if reuseArtwork {
		cachedBytes = a.npMeta.artworkBytes
	}
	a.npMeta = nowPlayingMeta{
		active:       true,
		title:        title,
		artist:       artist,
		album:        album,
		sourceID:     sourceID,
		itemID:       itemID,
		prevEpID:     prevEpID,
		nextEpID:     nextEpID,
		presetID:     presetID,
		artworkKey:   artworkSource,
		artworkBytes: cachedBytes,
	}
	a.npMu.Unlock()

	a.syncNowPlayingState(true)

	if artworkSource != "" && !reuseArtwork {
		go func(src string) {
			data := loadArtworkBytes(src)
			if len(data) == 0 {
				return
			}
			a.npMu.Lock()
			if !a.npMeta.active || a.npMeta.artworkKey != src {
				a.npMu.Unlock()
				return
			}
			a.npMeta.artworkBytes = data
			a.npMu.Unlock()
			a.syncNowPlayingState(true)
		}(artworkSource)
	}
}

// syncNowPlayingState 将当前播放器实时状态（播放/暂停、进度、时长、倍速）同步到 macOS 灵动岛与控制中心。
func (a *App) syncNowPlayingState(force bool) {
	if a.player == nil {
		return
	}
	a.npMu.Lock()
	meta := a.npMeta
	if !meta.active {
		a.npMu.Unlock()
		return
	}
	now := time.Now()
	if !force && now.Sub(a.npLastSyncAt) < 2*time.Second {
		a.npMu.Unlock()
		return
	}
	a.npLastSyncAt = now
	a.npMu.Unlock()

	st := a.player.GetPlaybackState()
	if !st.Active {
		return
	}
	rate := st.Speed
	if rate <= 0 {
		rate = 1.0
	}
	macisland.UpdateNowPlaying(macisland.NowPlayingInfo{
		Title:        meta.title,
		Artist:       meta.artist,
		Album:        meta.album,
		DurationSec:  st.DurationSec,
		ElapsedSec:   st.PositionSec,
		PlaybackRate: rate,
		Playing:      !st.Paused,
		CanNext:      meta.nextEpID != "",
		CanPrevious:  meta.prevEpID != "",
		ArtworkKey:   meta.artworkKey,
		ArtworkBytes: meta.artworkBytes,
	})
}

// clearNowPlaying 停止播放时清空系统媒体中心信息。
func (a *App) clearNowPlaying() {
	a.npMu.Lock()
	a.npMeta = nowPlayingMeta{}
	a.npLastSyncAt = time.Time{}
	a.npMu.Unlock()
	macisland.ClearNowPlaying()
}

// formatNowPlayingEpisode 生成适合灵动岛与控制中心展示的标题、副标题与专辑栏。
func formatNowPlayingEpisode(item model.MediaItem, ep model.EpisodeItem) (title, artist, album string) {
	if item.MediaType == model.MediaMovie {
		return item.Title, "AniKino", "电影"
	}
	epLabel := ""
	if ep.Episode > 0 {
		if ep.Episode == float64(int(ep.Episode)) {
			epLabel = fmt.Sprintf("第 %02d 集", int(ep.Episode))
		} else {
			epLabel = fmt.Sprintf("第 %g 集", ep.Episode)
		}
	}
	switch {
	case epLabel != "" && ep.EpisodeTitle != "" && ep.EpisodeTitle != item.Title && ep.EpisodeTitle != epLabel:
		title = fmt.Sprintf("%s · %s", epLabel, ep.EpisodeTitle)
	case epLabel != "":
		title = epLabel
	case ep.EpisodeTitle != "":
		title = ep.EpisodeTitle
	default:
		title = item.Title
	}
	artist = item.Title
	if ep.Season > 0 {
		album = fmt.Sprintf("第 %d 季 · AniKino", ep.Season)
	} else {
		album = "AniKino"
	}
	return title, artist, album
}

// loadArtworkBytes 从本地路径或 HTTP URL 读取封面字节（限制 2MB、5 秒超时）。
func loadArtworkBytes(src string) []byte {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil
	}
	const maxBytes = 2 << 20
	if !strings.HasPrefix(src, "http://") && !strings.HasPrefix(src, "https://") {
		f, err := os.Open(src)
		if err != nil {
			return nil
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxBytes))
		if err != nil || len(data) == 0 {
			return nil
		}
		return data
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil || len(data) == 0 {
		return nil
	}
	return data
}
