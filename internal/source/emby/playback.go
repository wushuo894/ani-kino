package emby

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

func (c *Client) SetPlayed(ctx context.Context, src model.MediaSource, targetItemID string, played bool) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	// 多版本单集 ID 格式为 "<embyItemID>::<mediaSourceID>"，还原真实 Emby ItemId
	realID := strings.SplitN(targetItemID, "::", 2)[0]
	if realID == "" {
		return errors.New("无效的条目 ID")
	}
	method := http.MethodPost
	if !played {
		method = http.MethodDelete
	}
	reqPath := fmt.Sprintf("/Users/%s/PlayedItems/%s", url.PathEscape(src.UserID), url.PathEscape(realID))
	return c.doRequest(ctx, BuildHTTPClient(src), src, method, reqPath)
}

// GetItemFavorite 查询 Emby / Jellyfin 服务端指定作品的真实收藏状态。
func (c *Client) GetItemFavorite(ctx context.Context, src model.MediaSource, targetItemID string) (bool, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return false, err
	}
	var it embyItem
	reqPath := fmt.Sprintf("/Users/%s/Items/%s?Fields=UserData", url.PathEscape(src.UserID), url.PathEscape(targetItemID))
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, reqPath, &it); err != nil {
		return false, err
	}
	return it.UserData.IsFavorite, nil
}

// SetFavorite 在 Emby / Jellyfin 服务端标记作品收藏 / 取消收藏。
func (c *Client) SetFavorite(ctx context.Context, src model.MediaSource, targetItemID string, favorite bool) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	method := http.MethodPost
	if !favorite {
		method = http.MethodDelete
	}
	reqPath := fmt.Sprintf("/Users/%s/FavoriteItems/%s", url.PathEscape(src.UserID), url.PathEscape(targetItemID))
	return c.doRequest(ctx, BuildHTTPClient(src), src, method, reqPath)
}

// HistoryTargets 分页收集原始单集标识，先读取再删除，避免列表收缩导致跳页。
func (c *Client) HistoryTargets(ctx context.Context, src model.MediaSource) ([]string, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	// 包括尚未达到续播阈值的短暂观看，避免清空后仍显示零散记录。
	if c.Native(ctx, src).Features["WatchHistory"] {
		var result struct{ IDs []string }
		err := c.getJSON(ctx, BuildHTTPClient(src), src, "/AniKino/WatchHistory/Targets", &result)
		return result.IDs, err
	}
	base := "/Users/" + url.PathEscape(src.UserID) + "/Items"
	paths := []string{base + "/Resume?Recursive=true&MediaTypes=Video&", base + "?Recursive=true&Filters=IsPlayed&IncludeItemTypes=Episode,Movie&SortBy=DatePlayed&SortOrder=Descending&"}
	client := BuildHTTPClient(src)
	const limit = 100
	seen := map[string]bool{}
	var ids []string
	for _, prefix := range paths {
		previous := ""
		for start := 0; ; {
			var page struct {
				Items            []embyItem
				TotalRecordCount int
			}
			path := fmt.Sprintf("%sStartIndex=%d&Limit=%d", prefix, start, limit)
			if err := c.getJSON(ctx, client, src, path, &page); err != nil {
				return nil, err
			}
			items, total := page.Items, page.TotalRecordCount
			if len(items) == 0 {
				if start < total {
					return nil, errors.New("服务端未返回完整观看记录")
				}
				break
			}
			var keys []string
			for _, it := range items {
				id := it.ID
				if id == "" {
					return nil, errors.New("观看记录缺少媒体标识")
				}
				keys = append(keys, id)
				if !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
			start += len(items)
			if total > 0 && start >= total || total == 0 && len(items) < limit {
				break
			}
			// 服务端忽略分页参数时停止，不能把不完整列表报告为成功。
			signature := strings.Join(keys, "\x00")
			if signature == previous {
				return nil, errors.New("服务端返回重复的观看记录分页")
			}
			previous = signature
		}
	}
	return ids, nil
}

// ClearWatchRecord 清除 Emby / Jellyfin 服务端单条条目的已看状态与播放进度。
func (c *Client) ClearWatchRecord(ctx context.Context, src model.MediaSource, targetItemID string) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	realID := strings.SplitN(targetItemID, "::", 2)[0]
	if realID == "" {
		return errors.New("无效的条目 ID")
	}
	httpClient := BuildHTTPClient(src)
	// 只有明确清除作品时才同时重置播放状态与明细。
	if c.Native(ctx, src).Features["WatchHistory"] {
		return c.doRequest(ctx, httpClient, src, http.MethodDelete, "/AniKino/WatchHistory/Items/"+url.PathEscape(realID))
	}
	// 先通过 UserData 重置进度与已看，再用 DELETE /PlayedItems 双重确保移出续播与历史
	userDataPath := fmt.Sprintf("/Users/%s/Items/%s/UserData", url.PathEscape(src.UserID), url.PathEscape(realID))
	progressErr := c.postJSON(ctx, httpClient, src, userDataPath, map[string]any{
		"PlaybackPositionTicks": 0,
		"Played":                false,
		"PlayCount":             0,
	})
	playedPath := fmt.Sprintf("/Users/%s/PlayedItems/%s", url.PathEscape(src.UserID), url.PathEscape(realID))
	return errors.Join(progressErr, c.doRequest(ctx, httpClient, src, http.MethodDelete, playedPath))
}

// HideFromResume 调用 Emby 原生 HideFromResume 接口将作品移出「继续观看 / 接下来观看」，同时保留已看记录。
func (c *Client) HideFromResume(ctx context.Context, src model.MediaSource, targetItemID string, hide bool) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	realID := strings.SplitN(strings.TrimSpace(targetItemID), "::", 2)[0]
	if realID == "" {
		return errors.New("无效的条目 ID")
	}
	httpClient := BuildHTTPClient(src)
	hideFlag := "false"
	if hide {
		hideFlag = "true"
	}
	reqPath := fmt.Sprintf("/Users/%s/Items/%s/HideFromResume?Hide=%s", url.PathEscape(src.UserID), url.PathEscape(realID), hideFlag)
	return c.doRequest(ctx, httpClient, src, http.MethodPost, reqPath)
}

func parseEmbyItemAndSourceID(targetItemID string) (itemID, mediaSourceID string) {
	parts := strings.SplitN(strings.TrimSpace(targetItemID), "::", 2)
	itemID = strings.TrimSpace(parts[0])
	if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
		mediaSourceID = strings.TrimSpace(parts[1])
	} else {
		mediaSourceID = itemID
	}
	return itemID, mediaSourceID
}

// GetPlaybackBookmark 单独读取正在上报的单集用户数据，避免重新加载整部剧的详情。
func (c *Client) GetPlaybackBookmark(ctx context.Context, src model.MediaSource, episodeID string) (model.PlaybackBookmark, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return model.PlaybackBookmark{}, err
	}
	itemID, _ := parseEmbyItemAndSourceID(episodeID)
	var item embyItem
	path := fmt.Sprintf("/Users/%s/Items/%s?Fields=UserData", url.PathEscape(src.UserID), url.PathEscape(itemID))
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &item); err != nil {
		return model.PlaybackBookmark{}, err
	}
	if item.ID == "" {
		return model.PlaybackBookmark{}, errors.New("Emby/Jellyfin 未返回单集用户数据")
	}
	return model.PlaybackBookmark{
		PositionSec: float64(item.UserData.PlaybackPositionTicks) / 10_000_000,
		Played:      item.UserData.Played, UpdatedAt: parseEmbyTimestamp(item.UserData.LastPlayedDate),
	}, nil
}

// ReportPlaybackStart 开播时向 Emby / Jellyfin 注册活动播放会话，使服务端实时显示正在播放并关联后续进度与历史。
func (c *Client) ReportPlaybackStart(ctx context.Context, src model.MediaSource, targetItemID, playSessionID string, posSec float64) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	realID, mediaSourceID := parseEmbyItemAndSourceID(targetItemID)
	if realID == "" {
		return nil
	}
	httpClient := BuildHTTPClient(src)
	ticks := int64(posSec * 10_000_000)
	if ticks < 0 {
		ticks = 0
	}
	return c.postJSON(ctx, httpClient, src, "/Sessions/Playing", map[string]any{
		"ItemId":        realID,
		"MediaSourceId": mediaSourceID,
		"PlaySessionId": playSessionID,
		"PlayMethod":    playbackReportMethod(ctx),
		"CanSeek":       true,
		"IsPaused":      false,
		"IsMuted":       false,
		"PositionTicks": ticks,
	})
}

// ReportPlaybackProgress 播放过程中定期向 Emby / Jellyfin 上报当前播放进度，避免闪退丢失进度。
func (c *Client) ReportPlaybackProgress(ctx context.Context, src model.MediaSource, targetItemID, playSessionID string, posSec float64, paused bool) error {
	event := "timeupdate"
	if paused {
		event = "pause"
	}
	return c.ReportPlaybackState(ctx, src, targetItemID, playSessionID, posSec, paused, event)
}

// ReportPlaybackState 上报暂停、恢复或播放位置变化。
func (c *Client) ReportPlaybackState(ctx context.Context, src model.MediaSource, targetItemID, playSessionID string, posSec float64, paused bool, eventName string) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	realID, mediaSourceID := parseEmbyItemAndSourceID(targetItemID)
	if realID == "" {
		return nil
	}
	httpClient := BuildHTTPClient(src)
	ticks := int64(posSec * 10_000_000)
	if ticks < 0 {
		ticks = 0
	}
	return c.postJSON(ctx, httpClient, src, "/Sessions/Playing/Progress", map[string]any{
		"ItemId":        realID,
		"MediaSourceId": mediaSourceID,
		"PlaySessionId": playSessionID,
		"PlayMethod":    playbackReportMethod(ctx),
		"CanSeek":       true,
		"IsPaused":      paused,
		"IsMuted":       false,
		"PositionTicks": ticks,
		"EventName":     eventName,
	})
}

// ReportPlaybackStopped 播放结束时向 Emby / Jellyfin 上报最终进度与会话停止，并在播完时标记已看。
func (c *Client) ReportPlaybackStopped(ctx context.Context, src model.MediaSource, targetItemID, playSessionID string, posSec, durSec float64, completed bool) error {
	return c.ReportPlaybackEnd(ctx, src, targetItemID, playSessionID, posSec, completed, false)
}

// ReportPlaybackEnd 结束远端会话并保留停止原因，允许分别诊断停止与标记已看失败。
func (c *Client) ReportPlaybackEnd(ctx context.Context, src model.MediaSource, targetItemID, playSessionID string, posSec float64, completed, failed bool) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	realID, mediaSourceID := parseEmbyItemAndSourceID(targetItemID)
	if realID == "" {
		return nil
	}
	httpClient := BuildHTTPClient(src)
	ticks := int64(posSec * 10_000_000)
	if ticks < 0 {
		ticks = 0
	}
	stopErr := c.postJSON(ctx, httpClient, src, "/Sessions/Playing/Stopped", map[string]any{
		"ItemId":        realID,
		"MediaSourceId": mediaSourceID,
		"PlaySessionId": playSessionID,
		"PlayMethod":    playbackReportMethod(ctx),
		"PositionTicks": ticks,
		"Failed":        failed,
	})
	if completed {
		return errors.Join(stopErr, c.SetPlayed(ctx, src, realID, true))
	}
	return stopErr
}

func (c *Client) postJSON(ctx context.Context, httpClient *http.Client, src model.MediaSource, reqPath string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := newAPIRequest(ctx, http.MethodPost, src, reqPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	// 保留 Emby 播放上报原有的标准头与旧头。
	if src.Type == model.SourceEmby {
		req.Header.Set("Authorization", req.Header.Get("X-Emby-Authorization"))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))}
	}
	return nil
}

// pickResumeEpisode 从单集列表中推导最合理的续播目标：
// 1. 优先选看到一半且未看完的集；2. 其次选最后一个已看集之后的下一集未看集；3. 否则留空回落第一集。
func pickResumeEpisode(eps []model.EpisodeItem) (string, float64) {
	// 1. 存在未看完的播放进度（> 5 秒）
	for i := len(eps) - 1; i >= 0; i-- {
		if !eps[i].Played && eps[i].PositionSec > 5 {
			return eps[i].ID, eps[i].PositionSec
		}
	}
	// 2. 找到最后一个已看集（排除 Season 0 特别篇干扰），定位其后的第一集未看集
	lastPlayedIdx := -1
	for i, ep := range eps {
		if ep.Season > 0 && ep.Played {
			lastPlayedIdx = i
		}
	}
	if lastPlayedIdx >= 0 {
		for j := lastPlayedIdx + 1; j < len(eps); j++ {
			// 同集的下一个版本不可自动续播，但同一版本的下一卷应优先于下一集。
			sameParts := eps[j].PartGroupID != "" && eps[j].PartGroupID == eps[lastPlayedIdx].PartGroupID
			if !eps[j].Played && (sameParts || eps[j].Season != eps[lastPlayedIdx].Season || eps[j].Episode != eps[lastPlayedIdx].Episode) {
				return eps[j].ID, eps[j].PositionSec
			}
		}
		// 若已全部看完，定位到最后一集
		return eps[lastPlayedIdx].ID, 0
	}
	return "", 0
}
