package emby

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"golang.org/x/sync/singleflight"
)

// NativeCapabilities 描述登录身份实际可用的原生能力，禁止从配置或 Emby 兼容版本猜测。
type NativeCapabilities struct {
	ProductName, ProductVersion, ServerID, UserID string
	ProtocolVersion                               int
	IsAdministrator                               bool
	Features                                      map[string]bool
}

type nativeEntry struct {
	caps    NativeCapabilities
	expires time.Time
}

type nativeCache struct {
	mu      sync.Mutex
	entries map[[32]byte]nativeEntry
	group   singleflight.Group
}

// nativeKey 隔离线路、用户和登录凭据，缓存键不直接持有令牌。
func nativeKey(src model.MediaSource) [32]byte {
	return sha256.Sum256([]byte(strings.Join([]string{src.ID, normalizeBaseURL(src.URL), src.UserID, effectiveToken(src)}, "\x00")))
}

// cachedNative 仅访问内存，播放源列表冷启动不等待网络。
func (c *Client) cachedNative(src model.MediaSource) (NativeCapabilities, bool) {
	c.native.mu.Lock()
	defer c.native.mu.Unlock()
	entry, ok := c.native.entries[nativeKey(src)]
	if !ok || !time.Now().Before(entry.expires) {
		return NativeCapabilities{}, false
	}
	return entry.caps, true
}

// Native 探测与 Emby 共用登录和线路。旧版、非原生服务、未来不兼容协议均回到原有接口。
func (c *Client) Native(ctx context.Context, src model.MediaSource) NativeCapabilities {
	if src.Type != model.SourceEmby || effectiveToken(src) == "" || ctx.Err() != nil {
		return NativeCapabilities{}
	}
	if caps, ok := c.cachedNative(src); ok {
		return caps
	}
	key := nativeKey(src)
	result := c.native.group.DoChan(string(key[:]), func() (any, error) {
		if caps, ok := c.cachedNative(src); ok {
			return caps, nil
		}
		probe, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		var caps NativeCapabilities
		err := c.getJSON(probe, BuildHTTPClient(src), src, "/AniKino/Capabilities", &caps)
		ttl := 5 * time.Minute
		if err != nil || caps.ProductName != "AniKinoServer" || caps.ProtocolVersion != 1 || caps.ServerID == "" || (caps.UserID != "" && caps.UserID != src.UserID) {
			caps = NativeCapabilities{}
			ttl = time.Minute
		}
		c.native.mu.Lock()
		defer c.native.mu.Unlock()
		if c.native.entries == nil {
			c.native.entries = make(map[[32]byte]nativeEntry)
		}
		for k, entry := range c.native.entries {
			if time.Now().After(entry.expires) {
				delete(c.native.entries, k)
			}
		}
		c.native.entries[key] = nativeEntry{caps, time.Now().Add(ttl)}
		return caps, nil
	})
	select {
	case <-ctx.Done():
		return NativeCapabilities{}
	case value := <-result:
		return value.Val.(NativeCapabilities)
	}
}

// ApplyNativeInfo 扩展字段只用于显示和选择入口，实际请求仍逐项检查已协商的能力。
func (c *Client) ApplyNativeInfo(src *model.MediaSource) bool {
	caps, ok := c.cachedNative(*src)
	if !ok {
		return false
	}
	before := src.Extra
	if caps.ServerID == "" && before["aniKinoServerId"] == "" {
		return false
	}
	src.Extra = maps.Clone(before)
	if src.Extra == nil {
		src.Extra = map[string]string{}
	}
	for _, k := range []string{"aniKinoServerId", "aniKinoVersion", "aniKinoFeatures"} {
		delete(src.Extra, k)
	}
	if caps.ServerID != "" {
		src.Extra["aniKinoServerId"] = caps.ServerID
		src.Extra["aniKinoVersion"] = caps.ProductVersion
		var names []string
		for _, name := range []string{"HomeShelves", "SeasonOutline", "WatchHistory", "ImageVersions", "LibraryEvents"} {
			if caps.Features[name] {
				names = append(names, name)
			}
		}
		src.Extra["aniKinoFeatures"] = strings.Join(names, ",")
	}
	return !maps.Equal(before, src.Extra)
}

// NativeShelves 首页只取一次聚合数据。指定库返回空数组表示已移除或当前账号已无权查看。
func (c *Client) NativeShelves(ctx context.Context, src model.MediaSource, libraryID string, limit int) ([]model.MediaShelf, error) {
	caps := c.Native(ctx, src)
	if !caps.Features["HomeShelves"] {
		return nil, errors.New("此服务器不支持原生首页")
	}
	var rows []struct {
		View struct {
			ID, Name, CollectionType string
			ImageTags                map[string]string
		}
		Items []embyItem
		Total int
	}
	path := fmt.Sprintf("/AniKino/Home/Shelves?AniKinoCards=true&Limit=%d", limit)
	if libraryID != "" {
		path += "&LibraryId=" + url.QueryEscape(libraryID)
	}
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &rows); err != nil {
		return nil, err
	}
	out := make([]model.MediaShelf, 0, len(rows))
	for _, row := range rows {
		view := row.View
		if view.ID == "" || (libraryID != "" && view.ID != libraryID) {
			return nil, errors.New("媒体库标识不匹配")
		}
		sh := model.MediaShelf{ID: view.ID, SourceID: src.ID, SourceType: src.Type, Title: view.Name, Collection: view.CollectionType, CanScan: caps.IsAdministrator, TotalCount: row.Total, Items: make([]model.MediaItem, 0, len(row.Items))}
		if tag := view.ImageTags["Primary"]; tag != "" {
			sh.CoverURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Primary?tag=%s&%s", normalizeBaseURL(src.URL), url.PathEscape(view.ID), url.QueryEscape(tag), mediaAuthQuery(src)))
		}
		for _, it := range row.Items {
			sh.Items = append(sh.Items, c.convertMediaItem(src, it))
		}
		out = append(out, sh)
	}
	return out, nil
}

// nativeHistory 使用每次播放自己的时间、进度及完成状态，重复播放同一集也有独立的记录 ID。
func (c *Client) nativeHistory(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	client := BuildHTTPClient(src)
	out := make([]model.ContinueWatchingItem, 0, min(limit, 100))
	seen := map[string]bool{}
	for start := 0; start < limit; {
		var page struct {
			TotalRecordCount int
			Items            []struct {
				ID, WatchedAt string
				Completed     bool
				PositionTicks int64
				Item          embyItem
			}
		}
		path := fmt.Sprintf("/AniKino/WatchHistory?AniKinoCards=true&StartIndex=%d&Limit=%d", start, min(100, limit-start))
		if err := c.getJSON(ctx, client, src, path, &page); err != nil {
			return out, err
		}
		for _, entry := range page.Items {
			if entry.ID == "" || seen[entry.ID] {
				continue
			}
			seen[entry.ID] = true
			it := entry.Item
			it.UserData.LastPlayedDate = entry.WatchedAt
			it.UserData.PlaybackPositionTicks = entry.PositionTicks
			it.UserData.Played = entry.Completed
			rec, ok := c.convertContinueItem(src, mediaAuthQuery(src), it, map[string]bool{}, true)
			if ok {
				rec.HistoryID = "anikino:" + src.ID + ":" + entry.ID
				out = append(out, rec)
			}
		}
		start += len(page.Items)
		if len(page.Items) == 0 || start >= page.TotalRecordCount {
			break
		}
	}
	return out[:min(limit, len(out))], nil
}

// DeleteNativeEntry 仅删除一条播放明细。不可回退到重置整集进度的 Emby 操作。
func (c *Client) DeleteNativeEntry(ctx context.Context, src model.MediaSource, id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/:") || !c.Native(ctx, src).Features["WatchHistory"] {
		return errors.New("无法删除这条观看记录")
	}
	return c.doRequest(ctx, BuildHTTPClient(src), src, http.MethodDelete, "/AniKino/WatchHistory/"+url.PathEscape(id))
}

// nativeOutline 按跨季队列的顺序合并首季卡片。遇到多版本或扫描期间目录变化时回退完整选集。
func (c *Client) nativeOutline(ctx context.Context, src model.MediaSource, id string) ([]embyItem, string, bool) {
	var page struct {
		Queue, Items     []embyItem
		Total            int
		NextUpID         string
		MultipleVersions bool
	}
	path := "/AniKino/Series/" + url.PathEscape(id) + "/Episodes?Outline=true&AniKinoCards=true"
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &page); err != nil || page.MultipleVersions || page.Total != len(page.Queue) || len(page.Items) == 0 {
		return nil, "", false
	}
	byID := make(map[string]embyItem, len(page.Items))
	for _, it := range page.Items {
		byID[it.ID] = it
	}
	for i, it := range page.Queue {
		if it.ID == "" || it.SeriesID != id || it.Type != "Episode" {
			return nil, "", false
		}
		if full, ok := byID[it.ID]; ok {
			if len(full.MediaSources) > 1 || full.PartCount > 1 || full.SeriesID != id {
				return nil, "", false
			}
			page.Queue[i] = full
			delete(byID, it.ID)
		} else {
			page.Queue[i].OutlineOnly = true
		}
	}
	return page.Queue, page.NextUpID, len(byID) == 0
}

// NativeSeason 切季只请求目标季的卡片，跨季队列继续供播放器使用。
func (c *Client) NativeSeason(ctx context.Context, src model.MediaSource, id string, season int) ([]model.EpisodeItem, error) {
	if !c.Native(ctx, src).Features["SeasonOutline"] {
		return nil, errors.New("服务器不支持分季加载")
	}
	var page struct{ Items []embyItem }
	path := fmt.Sprintf("/AniKino/Series/%s/Episodes?Season=%d&AniKinoCards=true", url.PathEscape(id), season)
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &page); err != nil {
		return nil, err
	}
	eps, _ := c.playbackOutline(ctx, BuildHTTPClient(src), src, id, page.Items)
	for i := range eps {
		eps[i].MediaPending = true
	}
	return eps, ctx.Err()
}

// HasNativeHistory 仅检查本次读取命中的能力缓存，不额外发起网络请求。
func (c *Client) HasNativeHistory(src model.MediaSource) bool {
	caps, ok := c.cachedNative(src)
	return ok && caps.Features["WatchHistory"]
}

// NativeEpisode 用户停留在某一集或直接起播时再协商该文件的轨道，避免整季触发探测。
func (c *Client) NativeEpisode(ctx context.Context, src model.MediaSource, seriesID, id string) (model.EpisodeItem, error) {
	if !c.Native(ctx, src).Features["SeasonOutline"] {
		return model.EpisodeItem{}, errors.New("原生分集不可用")
	}
	var item embyItem
	path := "/Users/" + url.PathEscape(src.UserID) + "/Items/" + url.PathEscape(id) + "?Fields=MediaSources,PartCount,Path,RunTimeTicks,UserData,CanDownload"
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &item); err != nil {
		return model.EpisodeItem{}, err
	}
	if item.ID != id || item.SeriesID != seriesID || item.Type != "Episode" {
		return model.EpisodeItem{}, errors.New("分集归属已变化")
	}
	return c.expandEpisodeVersions(src, seriesID, item)[0], nil
}
