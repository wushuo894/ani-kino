package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const (
	playDetailCacheTTL = 25 * time.Second
	playDetailCacheMax = 32
)

// playDetailCacheKey 组合来源与作品，避免不同来源的同名 ID 冲突。
func playDetailCacheKey(sourceID, itemID string) string {
	return sourceID + "\x00" + itemID
}

// clonePlayDetail 复制可变切片，避免修改缓存快照。
func clonePlayDetail(src model.PlayDetail) model.PlayDetail {
	out := src
	if len(src.Episodes) > 0 {
		out.Episodes = make([]model.EpisodeItem, len(src.Episodes))
		copy(out.Episodes, src.Episodes)
		for i := range out.Episodes {
			// 复制详情轨道列表，保持缓存与调用方的切片独立。
			out.Episodes[i].MediaTracks = append([]model.MediaTrack(nil), src.Episodes[i].MediaTracks...)
			if len(src.Episodes[i].Subtitles) > 0 {
				out.Episodes[i].Subtitles = make([]model.SubtitleTrack, len(src.Episodes[i].Subtitles))
				copy(out.Episodes[i].Subtitles, src.Episodes[i].Subtitles)
			}
			if len(src.Episodes[i].Markers) > 0 {
				out.Episodes[i].Markers = make([]model.EpisodeMarker, len(src.Episodes[i].Markers))
				copy(out.Episodes[i].Markers, src.Episodes[i].Markers)
			}
		}
	}
	return out
}

// invalidatePlayDetailCache 清理指定作品（或整源当 itemID 为空）的短时播放详情缓存。
func (a *App) invalidatePlayDetailCache(sourceID, itemID string) {
	if itemID == "" {
		a.recommendations.invalidate()
	}
	a.detailCacheMu.Lock()
	defer a.detailCacheMu.Unlock()
	// 清除旧请求的注册项，已等待的调用仍可收尾，但旧结果不能写回。
	if itemID != "" {
		key := playDetailCacheKey(sourceID, itemID)
		delete(a.detailCache, key)
		delete(a.detailFlights, key)
		return
	}
	prefix := sourceID + "\x00"
	for key := range a.detailCache {
		if sourceID == "" || strings.HasPrefix(key, prefix) {
			delete(a.detailCache, key)
		}
	}
	for key := range a.detailFlights {
		if sourceID == "" || strings.HasPrefix(key, prefix) {
			delete(a.detailFlights, key)
		}
	}
}

// GetWorkSummary fetches one work for favorites and cross-source checks without prefetching streams.
func (a *App) GetWorkSummary(sourceID, itemID string) (model.MediaItem, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return model.MediaItem{}, err
	}
	if src == nil || !a.isSourceVisible(*src) {
		return model.MediaItem{}, errors.New("播放源不可用")
	}
	if isLocalIndexedSource(src.Type) {
		item, err := a.store.GetLocalItem(itemID)
		if err != nil {
			return model.MediaItem{}, err
		}
		if item.SourceID != sourceID {
			return model.MediaItem{}, errors.New("作品不属于当前播放源")
		}
		item.SourceType = src.Type
		a.hydrateItemURLs(item)
		return *item, nil
	}
	var summary func(context.Context, model.MediaSource, string) (model.MediaItem, error)
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		summary = a.emby.GetWorkSummary
	case model.SourcePlex:
		summary = a.plex.GetWorkSummary
	default:
		if provider, err := a.registry.Get(src.Type); err == nil {
			if adapter, ok := provider.(interface {
				HasCapability(string) bool
				GetWorkSummary(context.Context, model.MediaSource, string) (model.MediaItem, error)
			}); ok && adapter.HasCapability("workSummary") {
				summary = adapter.GetWorkSummary
			}
		}
	}
	if summary == nil {
		detail, err := a.getPlayDetailCached(sourceID, itemID, true)
		return detail.Item, err
	}
	item, _, err := requestWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaItem, error) {
		return summary(ctx, candidate, itemID)
	})
	if !a.isSourceVisible(*src) {
		return model.MediaItem{}, errors.New("播放源不可用")
	}
	return item, err
}

// GetPlayDetail 聚合指定作品的剧场详情页数据与单集列表（兼容本地与 Emby/Jellyfin/Plex/ANI-RSS）。
// 详情页主动加载始终拉取最新数据并刷新短时缓存，同时通过 singleflight 合并同作品并发请求。
func (a *App) GetPlayDetail(sourceID, itemID string) (model.PlayDetail, error) {
	detail, err := a.getPlayDetailCached(sourceID, itemID, false)
	if err != nil {
		if offline, ok := a.downloadedPlayDetail(sourceID, itemID, ""); ok {
			return a.resumeDetail(offline, sourceID, true), nil
		}
		return detail, err
	}
	detail = a.resumeDetail(detail, sourceID, false)
	if err == nil && sourceID != "" && detail.LastEpisodeID != "" {
		a.prefetchResolveStreamAsync(sourceID, itemID, detail.LastEpisodeID)
	}
	return detail, err
}

// getPlayDetailCached 在 allowCache=true 时优先复用 25 秒内的新鲜详情缓存（供点击播放与切集秒开），
// 并在并发请求同一作品时通过 singleflight 合并为单次远端网络往返。
func (a *App) getPlayDetailCached(sourceID, itemID string, allowCache bool) (model.PlayDetail, error) {
	key := playDetailCacheKey(sourceID, itemID)
	now := time.Now()

	a.detailCacheMu.Lock()
	if allowCache && a.detailCache != nil {
		if entry, ok := a.detailCache[key]; ok && now.Before(entry.expiresAt) {
			a.detailCacheMu.Unlock()
			return clonePlayDetail(entry.detail), nil
		}
	}
	if a.detailFlights == nil {
		a.detailFlights = make(map[string]*playDetailFlight)
	}
	if flight, ok := a.detailFlights[key]; ok {
		a.detailCacheMu.Unlock()
		<-flight.done
		if flight.err != nil {
			return model.PlayDetail{}, flight.err
		}
		return clonePlayDetail(flight.detail), nil
	}
	flight := &playDetailFlight{done: make(chan struct{})}
	a.detailFlights[key] = flight
	a.detailCacheMu.Unlock()

	detail, err := a.fetchPlayDetail(sourceID, itemID)

	a.detailCacheMu.Lock()
	flight.detail = detail
	flight.err = err
	stillCurrent := a.detailFlights[key] == flight
	if stillCurrent {
		delete(a.detailFlights, key)
	}
	if stillCurrent && err == nil {
		if a.detailCache == nil {
			a.detailCache = make(map[string]playDetailCacheEntry)
		}
		if len(a.detailCache) >= playDetailCacheMax {
			expNow := time.Now()
			for k, v := range a.detailCache {
				if expNow.After(v.expiresAt) && expNow.After(v.episodesUntil) {
					delete(a.detailCache, k)
				}
			}
			if len(a.detailCache) >= playDetailCacheMax {
				for k := range a.detailCache {
					delete(a.detailCache, k)
					break
				}
			}
		}
		// 这个快照只在返回给调用方时克隆，避免在全局缓存锁内深拷贝整季轨道。
		var episodesUntil time.Time
		if detail.Item.SourceType == model.SourceEmby || detail.Item.SourceType == model.SourceJellyfin {
			episodesUntil = time.Now().Add(episodeIndexTTL)
		}
		a.detailCache[key] = playDetailCacheEntry{
			episodesUntil: episodesUntil,
			detail:        detail,
			expiresAt:     time.Now().Add(playDetailCacheTTL),
		}
	}
	close(flight.done)
	a.detailCacheMu.Unlock()

	if err != nil {
		return model.PlayDetail{}, err
	}
	return clonePlayDetail(detail), nil
}

func (a *App) fetchPlayDetail(sourceID, itemID string) (model.PlayDetail, error) {
	var detail model.PlayDetail
	var localSrcType string
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			localSrcType = src.Type
			if !isLocalIndexedSource(src.Type) {
				provider, pErr := a.registry.Get(src.Type)
				if pErr != nil {
					return detail, pErr
				}
				res, selected, err := requestWithSourceLine(a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (*model.PlayDetail, error) {
					// 浏览时只请求基础选集；独立下载等完整详情入口保持原有行为。
					if overview, ok := provider.(interface {
						GetPlayOverview(context.Context, model.MediaSource, string) (*model.PlayDetail, error)
					}); ok {
						return overview.GetPlayOverview(ctx, candidate, itemID)
					}
					return provider.GetPlayDetail(ctx, candidate, itemID)
				})
				src = &selected
				if err != nil {
					return detail, err
				}
				// 非服务端收藏源回填本地收藏状态
				if !a.hasRemoteFavorite(src.Type) {
					tmp := []model.MediaItem{res.Item}
					a.applyLocalFavorites(tmp)
					res.Item.Favorite = tmp[0].Favorite
				}
				// 无远端进度写入的源用本机进度续播，包括只有历史读取能力的插件。
				if a.playbackReporter(*src) == nil {
					if hist, err := a.store.GetWatchHistory(src.ID, itemID); err == nil && hist != nil && hist.EpisodeID != "" {
						if !hist.Completed && hist.PositionSec > 5 && res.EpisodeNextStart > 0 &&
							!slices.ContainsFunc(res.Episodes, func(ep model.EpisodeItem) bool { return ep.ID == hist.EpisodeID }) {
							// 把不在首屏的续播集带给详情页，后续分页按 ID 去重。
							if episode, err := a.lookupPagedEpisode(*src, itemID, hist.EpisodeID, hist.EpisodeTitle); err == nil && episode.ID != "" {
								episode.Season, episode.Episode = hist.Season, hist.Episode
								res.Episodes = append(res.Episodes, episode)
							}
						}
						for i := range res.Episodes {
							if res.Episodes[i].ID == hist.EpisodeID {
								if hist.Completed {
									res.Episodes[i].Played = true
								} else if hist.PositionSec > res.Episodes[i].PositionSec {
									res.Episodes[i].PositionSec = hist.PositionSec
									if hist.DurationSec > 0 {
										res.Episodes[i].DurationSec = hist.DurationSec
									}
								}
							}
						}
						if !hist.Completed && hist.PositionSec > 5 {
							res.LastEpisodeID = hist.EpisodeID
							res.LastPosition = hist.PositionSec
						} else if res.LastEpisodeID == "" {
							res.LastEpisodeID = hist.EpisodeID
							res.LastPosition = hist.PositionSec
						}
					}
				}
				return *res, nil
			}
		}
	}

	item, err := a.store.GetLocalItem(itemID)
	if err != nil {
		return detail, err
	}
	if localSrcType != "" {
		item.SourceType = localSrcType
	} else if src, sErr := a.store.GetSource(item.SourceID); sErr == nil && src != nil {
		item.SourceType = src.Type
	}
	a.hydrateItemURLs(item)
	item.BackdropURLs = a.collectLocalBackdropURLs(item)

	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return detail, err
	}
	for i := range eps {
		eps[i].ThumbURL = a.stream.FileURL(eps[i].ThumbPath)
		eps[i].StreamURL = a.stream.VideoURL(eps[i].ID)
		// 保留蓝光入口，使播放器可以读取本地和远程镜像的正片时间轴。
		if strings.EqualFold(filepath.Ext(eps[i].FilePath), ".iso") {
			eps[i].StreamURL = a.stream.BlurayISOURL(eps[i].FilePath)
		}
		for j := range eps[i].Subtitles {
			eps[i].Subtitles[j].URL = a.stream.FileURL(eps[i].Subtitles[j].FilePath)
		}
	}

	detail.Item = *item
	detail.Episodes = eps

	if hist, err := a.store.GetWatchHistory(item.SourceID, item.ID); err == nil && hist != nil {
		if hist.Completed {
			// 本地记录上一集已看完时，自动定位到下一集
			if nextEp := findNextEpisodeInSlice(eps, hist.EpisodeID); nextEp != nil {
				detail.LastEpisodeID = nextEp.ID
				detail.LastPosition = 0
			} else {
				detail.LastEpisodeID = hist.EpisodeID
				detail.LastPosition = 0
			}
		} else {
			detail.LastEpisodeID = hist.EpisodeID
			detail.LastPosition = hist.PositionSec
		}
	} else {
		// 若无 watch_history，根据单集已看标记推导下一集
		lastPlayedIdx := -1
		for i, ep := range eps {
			if ep.Season > 0 && ep.Played {
				lastPlayedIdx = i
			}
		}
		if lastPlayedIdx >= 0 {
			if nextEp := findNextEpisodeInSlice(eps, eps[lastPlayedIdx].ID); nextEp != nil {
				detail.LastEpisodeID = nextEp.ID
			} else {
				detail.LastEpisodeID = eps[lastPlayedIdx].ID
			}
		}
	}
	return detail, nil
}
