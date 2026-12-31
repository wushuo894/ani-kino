package emby

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// versionPartCount 优先使用当前剪辑版本的分卷数。
func (item *embyItem) versionPartCount(index int) int {
	if index < len(item.MediaSources) && item.MediaSources[index].PartCount != nil {
		return *item.MediaSources[index].PartCount
	}
	return item.PartCount
}

// versionRoot 返回服务端实际的视频条目 ID，备用版本的媒体源 ID 有时就是对应条目。
func (item *embyItem) versionRoot(index int) string {
	if index == 0 {
		return item.ID
	}
	ms := item.MediaSources[index]
	root := strings.TrimSpace(ms.ItemID)
	if root == "" || root == item.ID {
		root = strings.TrimSpace(ms.ID)
	}
	if root == item.ID {
		return ""
	}
	return root
}

// alternatePartRoot 构造备用版本自己的首卷，接口不可用时直链和字幕也指向同一版本。
func (item embyItem) alternatePartRoot(index int, root string) embyItem {
	item.ID = root
	item.MediaSources = item.MediaSources[index : index+1]
	item.RunTimeTicks = item.MediaSources[0].RunTimeTicks
	item.UserData.Played = false
	item.UserData.PlaybackPositionTicks = 0
	item.UserData.LastPlayedDate = ""
	return item
}

// partIndex 的生命周期随详情缓存结束。不同播放源、线路和版本之间不共享地址与鉴权。
type partIndex struct {
	loaders map[string]func(context.Context) []model.EpisodeItem
	roots   []string
	byPart  sync.Map
}

// playbackOutline 先返回每个版本的首卷，只提前展开最近有进度的分卷，确保续播指向正确文件。
func (c *Client) playbackOutline(ctx context.Context, client *http.Client, src model.MediaSource, workID string, entries []embyItem) ([]model.EpisodeItem, model.EpisodePartIndex) {
	eps := make([]model.EpisodeItem, 0, len(entries))
	idx := &partIndex{loaders: make(map[string]func(context.Context) []model.EpisodeItem)}
	recent := -1
	for i := range entries {
		entry := &entries[i]
		for version, first := range c.expandEpisodeVersions(src, workID, *entry) {
			if version == 0 && (first.Played || first.PositionSec > 5) && (recent < 0 || first.PlaybackUpdatedAt >= eps[recent].PlaybackUpdatedAt) {
				recent = len(eps)
			}
			count, root := entry.versionPartCount(version), entry.versionRoot(version)
			if count > 1 && root != "" {
				// 使用真实 ID 作为稳定的选段键，展开备用版本后仍能保留选中状态。
				if version > 0 {
					first = c.expandEpisodeVersions(src, workID, entry.alternatePartRoot(version, root))[0]
				}
				if version < len(entry.MediaSources) {
					first.EmbyMediaSourceID = entry.MediaSources[version].ID
				}
				first.PartCount = count
				idx.roots = append(idx.roots, root)
				idx.loaders[root] = idx.loader(c, client, src, *entry, version, first)
			}
			eps = append(eps, first)
		}
	}
	if len(idx.roots) == 0 {
		return eps, nil
	}
	if recent >= 0 && eps[recent].PartCount > 1 {
		parts := idx.loaders[eps[recent].ID](ctx)
		eps = slices.Replace(eps, recent, recent+1, parts...)
	}
	return eps, idx
}

// loader 同一版本只请求一次。详情选段和立即点击播放时，共享一次网络往返。
func (idx *partIndex) loader(c *Client, client *http.Client, src model.MediaSource, entry embyItem, version int, first model.EpisodeItem) func(context.Context) []model.EpisodeItem {
	var once sync.Once
	var parts []model.EpisodeItem
	return func(parent context.Context) []model.EpisodeItem {
		once.Do(func() {
			ctx, cancel := context.WithTimeout(parent, 5*time.Second)
			defer cancel()
			parts = c.versionParts(ctx, client, src, entry, version, first)
			if len(parts) == 0 {
				first.PartCount = 0
				parts = []model.EpisodeItem{first}
			}
			for _, part := range parts {
				idx.byPart.Store(part.ID, first.ID)
			}
		})
		return parts
	}
}

// Resolve 首卷直接定位；缓存中已展开的子卷利用反向索引定位。冷启动历史可能只提供子卷 ID。
func (idx *partIndex) Resolve(episodeID string) (string, []model.EpisodeItem) {
	root := episodeID
	if key, ok := idx.byPart.Load(episodeID); ok {
		root = key.(string)
	}
	if load, ok := idx.loaders[root]; ok {
		return root, load(context.Background())
	}
	// 仅在历史记录提供了未见过的子卷 ID 时按需查找，命中就停止，共用一个时间预算。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, key := range idx.roots {
		if ctx.Err() != nil {
			break
		}
		parts := idx.loaders[key](ctx)
		if slices.ContainsFunc(parts, func(ep model.EpisodeItem) bool { return ep.ID == episodeID }) {
			return key, parts
		}
	}
	return "", nil
}
