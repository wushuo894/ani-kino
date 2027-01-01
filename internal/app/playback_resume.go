package app

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store"
)

// remotePlaybackStart 优先取未确认的本机位置，但服务器已有更新时采用服务器位置。
func (a *App) remotePlaybackStart(src model.MediaSource, ep model.EpisodeItem, offline bool) float64 {
	key := playbackEpisodeKey(src.Type, ep.ID)
	pending, _ := a.store.GetPendingPlayback(context.Background(), src.ID, key)
	if offline && pending == nil {
		pending, _ = a.store.GetPlaybackCheckpoint(context.Background(), src.ID, key)
	}
	remote := model.PlaybackBookmark{PositionSec: ep.PositionSec, Played: ep.Played, UpdatedAt: ep.PlaybackUpdatedAt}
	if pending != nil && pending.Account == playbackAccount(src) && (offline || pendingMatchesRemote(*pending, remote)) {
		if !pending.History.Completed {
			return pending.History.PositionSec
		}
		return 0
	}
	if !ep.Played && ep.PositionSec > 5 {
		return ep.PositionSec
	}
	return 0
}

// resumeDetail 展示同一作品的待同步进度，缓存仍保留原始服务端值作为比对依据。
func (a *App) resumeDetail(detail model.PlayDetail, sourceID string, offline bool) model.PlayDetail {
	if sourceID == "" || isLocalIndexedSource(detail.Item.SourceType) {
		return detail
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil {
		return detail
	}
	var entries []store.PendingPlayback
	if offline {
		entries, err = a.store.ListPlaybackCheckpoints(context.Background(), sourceID)
	} else {
		entries, err = a.store.ListPendingPlayback(context.Background(), sourceID)
	}
	if err != nil || len(entries) == 0 {
		return detail
	}
	account := playbackAccount(*src)
	byEpisode := make(map[string]store.PendingPlayback)
	for _, pending := range entries {
		if pending.History.ItemID == detail.Item.ID && pending.Account == account {
			byEpisode[pending.EpisodeKey] = pending
		}
	}
	latest := int64(0)
	for i := range detail.Episodes {
		ep := &detail.Episodes[i]
		key := playbackEpisodeKey(src.Type, ep.ID)
		pending, ok := byEpisode[key]
		remote := model.PlaybackBookmark{PositionSec: ep.PositionSec, Played: ep.Played, UpdatedAt: ep.PlaybackUpdatedAt}
		if !ok || (!offline && !pendingMatchesRemote(pending, remote)) {
			continue
		}
		h := pending.History
		ep.Played, ep.PositionSec = h.Completed, h.PositionSec
		if h.DurationSec > 0 {
			ep.DurationSec = h.DurationSec
		}
		if !h.Completed && (h.UpdatedAt > latest || h.UpdatedAt == latest && ep.ID == h.EpisodeID) {
			latest = h.UpdatedAt
			detail.LastEpisodeID, detail.LastPosition = ep.ID, h.PositionSec
		} else if h.Completed && detail.LastEpisodeID == ep.ID {
			detail.LastEpisodeID, detail.LastPosition = "", 0
			if next := findNextEpisodeInSlice(detail.Episodes, ep.ID); next != nil {
				detail.LastEpisodeID = next.ID
			}
		}
	}
	return detail
}

// GetDownloadedPlayDetail 仅使用本地下载和观看进度构建离线选集列表。
func (a *App) GetDownloadedPlayDetail(sourceID, itemID string) (model.PlayDetail, error) {
	detail, ok := a.downloadedPlayDetail(sourceID, itemID, "")
	if !ok {
		return model.PlayDetail{}, errors.New("没有可播放的本地下载")
	}
	return a.resumeDetail(detail, sourceID, true), nil
}

// downloadedPlayDetail 保证服务器离线时，已经下载的文件仍能从待同步位置续播。
func (a *App) downloadedPlayDetail(sourceID, itemID, episodeID string) (model.PlayDetail, bool) {
	if a.downloader == nil || sourceID == "" {
		return model.PlayDetail{}, false
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return model.PlayDetail{}, false
	}
	var detail model.PlayDetail
	foundRequested := episodeID == ""
	for _, task := range a.downloader.List() {
		if task.SourceID != sourceID || task.ItemID != itemID || task.Status != model.DownloadStatusCompleted || task.FileMissing {
			continue
		}
		if detail.Item.ID == "" {
			detail.Item = model.MediaItem{ID: itemID, SourceID: sourceID, SourceType: src.Type,
				MediaType: task.MediaType, Title: task.Title, OriginalTitle: task.OriginalTitle, PosterURL: task.PosterURL}
		}
		foundRequested = foundRequested || task.EpisodeID == episodeID
		detail.Episodes = append(detail.Episodes, model.EpisodeItem{
			ID: task.EpisodeID, ItemID: itemID, Season: task.Season, Episode: task.Episode,
			EpisodeTitle: task.EpisodeTitle, FilePath: task.SavePath, VersionLabel: task.VersionLabel,
		})
	}
	sort.SliceStable(detail.Episodes, func(i, j int) bool {
		left, right := detail.Episodes[i], detail.Episodes[j]
		if left.Season != right.Season {
			return left.Season < right.Season
		}
		return left.Episode < right.Episode
	})
	return detail, foundRequested && len(detail.Episodes) > 0
}

// pendingMatchesRemote 保留断网时的本地进度，服务端明确返回更新的状态时让服务端胜出。
func pendingMatchesRemote(pending store.PendingPlayback, remote model.PlaybackBookmark) bool {
	if samePlaybackBookmark(pending.Base, remote) {
		return true
	}
	if pending.Base != nil && remote.UpdatedAt == 0 && pending.Base.Played == remote.Played &&
		math.Abs(pending.Base.PositionSec-remote.PositionSec) < 0.01 {
		// 一些插件的详情没有时间字段，继续保留本机位置。补传仍须重新核对远端时间。
		return true
	}
	return remote.UpdatedAt == 0 && remote.PositionSec == 0 && !remote.Played && pending.Base == nil
}

// withPendingPlayback 合并尚未确认的本机进度，不让旧的远端列表覆盖刚保存的位置。
func (a *App) withPendingPlayback(items []model.ContinueWatchingItem, sourceID string, limit int, continueOnly bool) []model.ContinueWatchingItem {
	pending, err := a.store.ListPendingPlayback(context.Background(), sourceID)
	if err != nil || len(pending) == 0 {
		return items
	}
	visible := make(map[string]model.MediaSource)
	if sources, err := a.store.ListSources(); err == nil {
		for _, src := range a.filterVisibleSources(sources) {
			visible[src.ID] = src
		}
	}
	type itemKey struct{ source, item, episode string }
	latest := make(map[itemKey]store.PendingPlayback)
	for _, entry := range pending {
		h := entry.History
		src, ok := visible[h.SourceID]
		key := itemKey{source: h.SourceID, item: h.ItemID}
		if !continueOnly {
			key.episode = entry.EpisodeKey
		}
		if _, exists := latest[key]; !exists && ok && entry.Account == playbackAccount(src) {
			latest[key] = entry
		}
	}
	// 待补传进度最多替换同一集最新的一次播放，不能遮住之前的重看明细。
	compared := map[itemKey]bool{}
	out := make([]model.ContinueWatchingItem, 0, len(items)+len(latest))
	for _, item := range items {
		key := itemKey{source: item.Item.SourceID, item: item.Item.ID}
		remoteKey := playbackEpisodeKey(visible[key.source].Type, item.EpisodeID)
		if !continueOnly {
			key.episode = remoteKey
		}
		entry, ok := latest[key]
		if !continueOnly && strings.HasPrefix(item.HistoryID, "anikino:") {
			ok = ok && !compared[key]
			compared[key] = true
		}
		if !ok {
			out = append(out, item)
			continue
		}
		remote := model.PlaybackBookmark{PositionSec: item.PositionSec, Played: item.Completed, UpdatedAt: item.UpdatedAt}
		if remoteKey == entry.EpisodeKey && pendingMatchesRemote(entry, remote) ||
			remoteKey != entry.EpisodeKey && item.UpdatedAt <= entry.History.UpdatedAt {
			continue
		}
		// 更新的远端条目胜出，尤其是另一台设备已经切换到其他集时。
		delete(latest, key)
		out = append(out, item)
	}
	for _, entry := range latest {
		h := entry.History
		if continueOnly && (h.Completed || h.PositionSec < 5) {
			continue
		}
		pct := 0
		if h.DurationSec > 0 {
			pct = int(min(100, h.PositionSec*100/h.DurationSec))
		}
		item := model.MediaItem{ID: h.ItemID, SourceID: h.SourceID, SourceType: h.SourceType,
			MediaType: h.MediaType, Title: h.Title, PosterURL: h.PosterURL, BackdropURL: h.BackdropURL}
		a.hydrateHistoryItemMedia(&item)
		out = append(out, model.ContinueWatchingItem{
			HistoryID: "pending:" + entry.Revision, Item: item, EpisodeID: h.EpisodeID,
			Season: h.Season, Episode: h.Episode, EpisodeTitle: h.EpisodeTitle,
			PositionSec: h.PositionSec, DurationSec: h.DurationSec, ProgressPct: pct,
			Completed: h.Completed, UpdatedAt: h.UpdatedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

type playbackHistoryKey struct{ source, item, episode, record string }

// historyKey keeps records from different episodes distinct, even if a provider reuses a work ID.
func historyKey(item model.ContinueWatchingItem) playbackHistoryKey {
	return playbackHistoryKey{item.Item.SourceID, item.Item.ID, item.EpisodeID, item.HistoryID}
}

// mergePlaybackLists keeps the remote record for the same episode in history, or same work for resume.
func mergePlaybackLists(remote, local []model.ContinueWatchingItem, limit int, continueOnly bool) []model.ContinueWatchingItem {
	key := func(item model.ContinueWatchingItem) playbackHistoryKey {
		k := playbackHistoryKey{source: item.Item.SourceID, item: item.Item.ID}
		if !continueOnly {
			k.episode = item.EpisodeID
		}
		return k
	}
	remoteEpisodes := make(map[playbackHistoryKey]bool, len(remote))
	for _, item := range remote {
		remoteEpisodes[key(item)] = true
	}
	for _, item := range local {
		if !remoteEpisodes[key(item)] {
			remote = append(remote, item)
		}
	}
	sort.SliceStable(remote, func(i, j int) bool { return remote[i].UpdatedAt > remote[j].UpdatedAt })
	return remote[:min(len(remote), limit)]
}
