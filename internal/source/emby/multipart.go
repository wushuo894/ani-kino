package emby

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// expandPlaybackItems 预取每个版本自己的分卷，切换时不复用其他版本的队列。
// 用固定槽位保存结果，网络完成顺序不会改变原来的季、集和版本顺序。
func (c *Client) expandPlaybackItems(ctx context.Context, client *http.Client, src model.MediaSource, workID string, entries []embyItem) []model.EpisodeItem {
	type version struct {
		entry *embyItem
		index int
		first model.EpisodeItem
		parts []model.EpisodeItem
	}
	var versions []version
	var jobs []int
	for i := range entries {
		entry := &entries[i]
		for index, first := range c.expandEpisodeVersions(src, workID, *entry) {
			count := entry.PartCount
			if len(entry.MediaSources) > index && entry.MediaSources[index].PartCount != nil {
				count = *entry.MediaSources[index].PartCount
			}
			if count > 1 {
				jobs = append(jobs, len(versions))
			}
			versions = append(versions, version{entry: entry, index: index, first: first})
		}
	}
	if len(jobs) > 0 {
		// 补充请求共用超时预算，服务端不支持该接口时仍可播放原条目。
		partsCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var workers sync.WaitGroup
		for worker := 0; worker < min(4, len(jobs)); worker++ {
			workers.Go(func() {
				for i := worker; i < len(jobs) && partsCtx.Err() == nil; i += 4 {
					v := &versions[jobs[i]]
					v.parts = c.versionParts(partsCtx, client, src, *v.entry, v.index, v.first)
				}
			})
		}
		workers.Wait()
	}

	out := make([]model.EpisodeItem, 0, len(versions))
	for _, v := range versions {
		if len(v.parts) == 0 {
			out = append(out, v.first)
		} else {
			out = append(out, v.parts...)
		}
	}
	return out
}

// versionParts 按服务端视频条目 ID 查找后续文件，绝不能用整部剧 ID 或本地复合版本 ID。
func (c *Client) versionParts(ctx context.Context, client *http.Client, src model.MediaSource, entry embyItem, index int, first model.EpisodeItem) []model.EpisodeItem {
	rootID := entry.ID
	if len(entry.MediaSources) > index {
		ms := entry.MediaSources[index]
		if index > 0 {
			// Jellyfin 的备用版本通常以 MediaSource.Id 标识对应视频。
			rootID = strings.TrimSpace(ms.ItemID)
			if rootID == "" || rootID == entry.ID {
				rootID = strings.TrimSpace(ms.ID)
			}
			if rootID == entry.ID {
				return nil
			}
		}
		first.EmbyMediaSourceID = ms.ID
	}
	if rootID == "" {
		return nil
	}
	var result struct {
		Items []embyItem
	}
	endpoint := fmt.Sprintf("/Videos/%s/AdditionalParts?userId=%s&Fields=MediaSources,Path,UserData,RunTimeTicks,CanDownload",
		url.PathEscape(rootID), url.QueryEscape(src.UserID))
	if err := c.getJSON(ctx, client, src, endpoint, &result); err != nil || len(result.Items) == 0 {
		return nil
	}

	// 部分服务端重复返回首卷。只保留有效且唯一的条目，缺少序号时遵循接口的原始顺序。
	seen := map[string]bool{rootID: true, entry.ID: true}
	others := make([]embyItem, 0, len(result.Items))
	numbered := true
	for _, part := range result.Items {
		part.ID = strings.TrimSpace(part.ID)
		if part.ID == "" || seen[part.ID] {
			continue
		}
		seen[part.ID] = true
		if part.PartNumber <= 0 {
			numbered = false
		}
		others = append(others, part)
	}
	if len(others) == 0 {
		return nil
	}
	if numbered {
		slices.SortStableFunc(others, func(a, b embyItem) int { return a.PartNumber - b.PartNumber })
	}

	if index > 0 {
		// 备用版本的首卷也有自己的用户进度。缺失时从零开始，不能沿用主版本的时间点。
		entry.ID = rootID
		entry.MediaSources = entry.MediaSources[index : index+1]
		entry.UserData.Played = false
		entry.UserData.PlaybackPositionTicks = 0
		entry.UserData.LastPlayedDate = ""
		entry.RunTimeTicks = entry.MediaSources[0].RunTimeTicks
		c.fillPartMetadata(ctx, client, src, &entry)
		original := first
		first = c.expandEpisodeVersions(src, first.ItemID, entry)[0]
		first.EmbyMediaSourceID = original.EmbyMediaSourceID
		first.VersionLabel = original.VersionLabel
	}
	if len(entry.MediaSources) > 0 {
		setPartRuntime(&first, entry.MediaSources[0].RunTimeTicks)
	}
	parts := []model.EpisodeItem{first}
	for i := range others {
		part := &others[i]
		// AdditionalParts 有时只带 Id、Name 和 Path。补齐失败仍能按分卷 ID 直放。
		if len(part.MediaSources) == 0 {
			c.fillPartMetadata(ctx, client, src, part)
		}
		ep := c.expandEpisodeVersions(src, first.ItemID, *part)[0]
		if len(part.MediaSources) > 0 {
			ep.EmbyMediaSourceID = part.MediaSources[0].ID
			setPartRuntime(&ep, part.MediaSources[0].RunTimeTicks)
		}
		if ep.FilePath == "" {
			ep.FilePath = part.Path
		}
		if ep.ThumbURL == "" {
			ep.ThumbURL = first.ThumbURL
		}
		if ep.CanDownload == nil {
			ep.CanDownload = first.CanDownload
		}
		parts = append(parts, ep)
	}
	for i := range parts {
		ep := &parts[i]
		ep.PartGroupID, ep.PartIndex, ep.PartCount = first.ID, i+1, len(parts)
		ep.Season, ep.SeasonTitle, ep.Episode, ep.EpisodeEnd = first.Season, first.SeasonTitle, first.Episode, first.EpisodeEnd
		ep.VersionLabel = first.VersionLabel
		ep.EpisodeTitle = fmt.Sprintf("第 %d/%d 卷", i+1, len(parts))
		if first.EpisodeTitle != "" && !strings.EqualFold(entry.Type, "Movie") {
			ep.EpisodeTitle = first.EpisodeTitle + " · " + ep.EpisodeTitle
		}
	}
	return parts
}

// setPartRuntime 优先使用分卷文件的实际时长，避免把整部电影的总时长用于首卷。
func setPartRuntime(ep *model.EpisodeItem, ticks int64) {
	if ticks <= 0 {
		return
	}
	ep.DurationSec = float64(ticks) / 10_000_000
	ep.Runtime = ""
	if minutes := ticks / 600_000_000; minutes > 0 {
		ep.Runtime = fmt.Sprintf("%d 分钟", minutes)
	}
}

// fillPartMetadata 只接受同一条目的元数据，保留已经选定的媒体源及其字幕、轨道。
func (c *Client) fillPartMetadata(ctx context.Context, client *http.Client, src model.MediaSource, part *embyItem) {
	if ctx.Err() != nil {
		return
	}
	var full embyItem
	endpoint := fmt.Sprintf("/Users/%s/Items/%s?Fields=MediaSources,Path,UserData,RunTimeTicks,CanDownload", url.PathEscape(src.UserID), url.PathEscape(part.ID))
	if err := c.getJSON(ctx, client, src, endpoint, &full); err != nil || full.ID != part.ID {
		return
	}
	if len(part.MediaSources) == 0 {
		part.MediaSources = full.MediaSources
	}
	if full.RunTimeTicks > 0 {
		part.RunTimeTicks = full.RunTimeTicks
	}
	if full.Path != "" {
		part.Path = full.Path
	}
	if full.CanDownload != nil {
		part.CanDownload = full.CanDownload
	}
	if full.UserData.Played || full.UserData.PlaybackPositionTicks > 0 || full.UserData.LastPlayedDate != "" {
		part.UserData = full.UserData
	}
}

// PlaybackTarget 复用已有的条目::媒体源协议，历史键和界面选段仍使用真实条目 ID。
func PlaybackTarget(episodeID, mediaSourceID string) string {
	if mediaSourceID == "" || episodeID == mediaSourceID {
		return episodeID
	}
	return episodeID + "::" + mediaSourceID
}
