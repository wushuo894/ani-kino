package emby

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// nativeCapabilities 仅用于添加或编辑播放源时识别服务器与协议版本。
type nativeCapabilities struct {
	ProductName, ProductVersion, ServerID, UserID string
	ProtocolVersion                               int
	IsAdministrator                               bool
	Features                                      map[string]bool
}

// DetectNative 在认证成功后保存可用的原生功能。老版本、普通 Emby 和探测失败的源沿用兼容接口。
func (c *Client) DetectNative(ctx context.Context, src *model.MediaSource) {
	if src.Type != model.SourceEmby {
		return
	}
	// 修改地址或账号时清除旧服务器的信息，保留已经验证的动态入口等其他配置。
	src.Extra = maps.Clone(src.Extra)
	for _, key := range []string{"aniKinoServerId", "aniKinoVersion", "aniKinoFeatures", "aniKinoCanScan"} {
		delete(src.Extra, key)
	}
	if effectiveToken(*src) == "" || ctx.Err() != nil {
		return
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var caps nativeCapabilities
	err := c.getJSON(probe, BuildHTTPClient(*src), *src, "/AniKino/Capabilities", &caps)
	if err != nil || caps.ProductName != "AniKinoServer" || caps.ProtocolVersion != 1 || caps.ServerID == "" ||
		(caps.UserID != "" && caps.UserID != src.UserID) {
		return
	}

	// 只保存当前客户端实际使用的能力，避免依赖未实现的服务端特性。
	var features []string
	for _, name := range []string{"HomeShelves", "SeasonOutline", "WatchHistory", "ImageVersions", "MergedResume"} {
		if caps.Features[name] {
			features = append(features, name)
		}
	}
	if src.Extra == nil {
		src.Extra = make(map[string]string)
	}
	src.Extra["aniKinoServerId"] = caps.ServerID
	src.Extra["aniKinoVersion"] = caps.ProductVersion
	src.Extra["aniKinoFeatures"] = strings.Join(features, ",")
	// 仅控制首页扫描按钮的展示，实际执行扫描仍由服务端校验当前账号权限。
	src.Extra["aniKinoCanScan"] = strconv.FormatBool(caps.IsAdministrator)
}

// hasNativeFeature 只读已保存的能力，启动、切换线路与浏览时均不重新探测。
func hasNativeFeature(src model.MediaSource, feature string) bool {
	if src.Type != model.SourceEmby || src.Extra["aniKinoServerId"] == "" {
		return false
	}
	for name := range strings.SplitSeq(src.Extra["aniKinoFeatures"], ",") {
		if name == feature {
			return true
		}
	}
	return false
}

// nativeShelves 一次获取当前用户可见的所有媒体库及海报。
func (c *Client) nativeShelves(ctx context.Context, src model.MediaSource, limit int) ([]model.MediaShelf, error) {
	var rows []struct {
		View struct {
			ID, Name, CollectionType string
			ImageTags                map[string]string
		}
		Items []embyItem
		Total int
	}
	path := fmt.Sprintf("/AniKino/Home/Shelves?AniKinoCards=true&Limit=%d", limit)
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &rows); err != nil {
		return nil, err
	}
	out := make([]model.MediaShelf, 0, len(rows))
	for _, row := range rows {
		view := row.View
		if view.ID == "" {
			return nil, errors.New("媒体库标识不匹配")
		}
		sh := model.MediaShelf{ID: view.ID, SourceID: src.ID, SourceType: src.Type, Title: view.Name, Collection: view.CollectionType, CanScan: src.Extra["aniKinoCanScan"] == "true", TotalCount: row.Total, Items: make([]model.MediaItem, 0, len(row.Items))}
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
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/:") || !hasNativeFeature(src, "WatchHistory") {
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
	if !hasNativeFeature(src, "SeasonOutline") {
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

// HasNativeHistory 判断播放源是否使用服务端逐次观看记录。
func (c *Client) HasNativeHistory(src model.MediaSource) bool {
	return hasNativeFeature(src, "WatchHistory")
}

// NativeEpisode 用户停留在某一集或直接起播时再协商该文件的轨道，避免整季触发探测。
func (c *Client) NativeEpisode(ctx context.Context, src model.MediaSource, seriesID, id string) (model.EpisodeItem, error) {
	if !hasNativeFeature(src, "SeasonOutline") {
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
