package emby

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/scraper"
)

// RefreshLibrary 触发 Emby / Jellyfin 服务端扫描指定媒体库（需管理员权限；libraryID 为空时扫描全部媒体库）。
func (c *Client) RefreshLibrary(ctx context.Context, src model.MediaSource, libraryID string) error {
	return c.RefreshItem(ctx, src, libraryID, true, false)
}

// RefreshItem 触发 Emby / Jellyfin 服务端刷新指定媒体库、剧集、电影或单集元数据（需管理员权限）。
// targetID 为空时刷新全部媒体库；force=true 时使用 FullRefresh 并替换全部元数据与图像。
func (c *Client) RefreshItem(ctx context.Context, src model.MediaSource, targetID string, recursive, force bool) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有服务端管理员权限，无法执行刮削")
	}
	httpClient := BuildHTTPClient(src)
	id := strings.TrimSpace(targetID)
	if id == "" {
		return c.doRequest(ctx, httpClient, src, http.MethodPost, "/Library/Refresh")
	}
	mode := "Default"
	replace := "false"
	if force {
		mode = "FullRefresh"
		replace = "true"
	}
	rec := "false"
	if recursive {
		rec = "true"
	}
	reqPath := fmt.Sprintf(
		"/Items/%s/Refresh?Recursive=%s&ImageRefreshMode=%s&MetadataRefreshMode=%s&ReplaceAllImages=%s&ReplaceAllMetadata=%s",
		url.PathEscape(id), rec, mode, mode, replace, replace,
	)
	return c.doRequest(ctx, httpClient, src, http.MethodPost, reqPath)
}

// RemoteSearch 调用 Emby / Jellyfin 服务端自带的 RemoteSearch 接口搜索候选匹配（无需本地配置 TMDB Key）。
func (c *Client) RemoteSearch(ctx context.Context, src model.MediaSource, query, mediaType string, year int) ([]model.TMDBSearchResult, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	if !c.IsAdministrator(ctx, src) {
		return nil, errors.New("当前账号没有服务端管理员权限")
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []model.TMDBSearchResult{}, nil
	}
	endpoint := "/Items/RemoteSearch/Movie"
	outType := model.MediaMovie
	if strings.EqualFold(mediaType, model.MediaSeries) || strings.EqualFold(mediaType, "tv") || strings.EqualFold(mediaType, "series") {
		endpoint = "/Items/RemoteSearch/Series"
		outType = model.MediaSeries
	}
	searchInfo := map[string]any{
		"Name": q,
	}
	if year > 1800 {
		searchInfo["Year"] = year
	}
	payload := map[string]any{
		"SearchInfo":         searchInfo,
		"SearchProviderName": "TheMovieDb",
	}
	var rawResults []struct {
		Name           string            `json:"Name"`
		ProductionYear int               `json:"ProductionYear"`
		Overview       string            `json:"Overview"`
		ImageURL       string            `json:"ImageUrl"`
		ProviderIds    map[string]string `json:"ProviderIds"`
	}
	httpClient := BuildHTTPClient(src)
	if err := c.postJSONDecode(ctx, httpClient, src, endpoint, payload, &rawResults); err != nil {
		return nil, err
	}
	out := make([]model.TMDBSearchResult, 0, len(rawResults))
	for _, r := range rawResults {
		tmdbStr := ""
		for k, v := range r.ProviderIds {
			if strings.EqualFold(k, "Tmdb") {
				tmdbStr = strings.TrimSpace(v)
				break
			}
		}
		tmdbID, err := strconv.Atoi(tmdbStr)
		if err != nil || tmdbID <= 0 {
			continue
		}
		out = append(out, model.TMDBSearchResult{
			TMDBID:    tmdbID,
			MediaType: outType,
			Title:     strings.TrimSpace(r.Name),
			Year:      r.ProductionYear,
			Overview:  strings.TrimSpace(r.Overview),
			PosterURL: c.wrapImage(src, strings.TrimSpace(r.ImageURL)),
		})
	}
	return out, nil
}

// RematchItem 更改 Emby / Jellyfin 作品的 TMDB 匹配并强制刷新元数据（需管理员权限）。
func (c *Client) RematchItem(ctx context.Context, src model.MediaSource, itemID, mediaType string, tmdbID int, title string, year int) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有服务端管理员权限，无法更改匹配")
	}
	id := strings.TrimSpace(itemID)
	if id == "" || tmdbID <= 0 {
		return errors.New("作品 ID 或 TMDB ID 无效")
	}
	httpClient := BuildHTTPClient(src)
	tmdbStr := strconv.Itoa(tmdbID)

	// 1. 优先走 Emby / Jellyfin 标准识别接口 POST /Items/RemoteSearch/Apply/{id}?ReplaceAllImages=true
	applyPayload := map[string]any{
		"Name":               strings.TrimSpace(title),
		"ProviderIds":        map[string]string{"Tmdb": tmdbStr},
		"SearchProviderName": "TheMovieDb",
	}
	if year > 1800 {
		applyPayload["ProductionYear"] = year
	}
	applyPath := fmt.Sprintf("/Items/RemoteSearch/Apply/%s?ReplaceAllImages=true", url.PathEscape(id))
	if err := c.postJSONDecode(ctx, httpClient, src, applyPath, applyPayload, nil); err == nil {
		return nil
	}

	// 2. 兜底：读取完整 Item JSON → 更新 ProviderIds.Tmdb → POST /Items/{id} → 触发强制刷新
	var rawItem map[string]any
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/Users/%s/Items/%s", url.PathEscape(src.UserID), url.PathEscape(id)), &rawItem); err != nil {
		return fmt.Errorf("读取服务端作品元数据失败：%w", err)
	}
	pids, _ := rawItem["ProviderIds"].(map[string]any)
	if pids == nil {
		pids = make(map[string]any)
	}
	pids["Tmdb"] = tmdbStr
	rawItem["ProviderIds"] = pids
	if err := c.postJSONDecode(ctx, httpClient, src, "/Items/"+url.PathEscape(id), rawItem, nil); err != nil {
		return fmt.Errorf("更新服务端 TMDB ID 失败：%w", err)
	}
	recursive := strings.EqualFold(mediaType, model.MediaSeries) || strings.EqualFold(mediaType, "series")
	return c.RefreshItem(ctx, src, id, recursive, true)
}

// detectEpisodeGroupProviderKey 通过 Emby /Items/{id}/ExternalIdInfos 自动探测神医助手（StrmAssistant）注册的剧集组外部 ID Key。
func (c *Client) detectEpisodeGroupProviderKey(ctx context.Context, httpClient *http.Client, src model.MediaSource, itemID string) string {
	var infos []struct {
		Name            string `json:"Name"`
		Key             string `json:"Key"`
		UrlFormatString string `json:"UrlFormatString"`
	}
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/Items/%s/ExternalIdInfos", url.PathEscape(itemID)), &infos); err != nil {
		return ""
	}
	for _, info := range infos {
		key := strings.TrimSpace(info.Key)
		if key == "" {
			continue
		}
		keyLow := strings.ToLower(key)
		nameLow := strings.ToLower(info.Name)
		urlLow := strings.ToLower(info.UrlFormatString)
		if strings.Contains(urlLow, "episode_group") ||
			strings.Contains(keyLow, "episodegroup") ||
			strings.Contains(keyLow, "episode_group") ||
			strings.Contains(keyLow, "tmdbeg") ||
			strings.Contains(nameLow, "剧集组") ||
			strings.Contains(nameLow, "episode group") {
			return key
		}
	}
	return ""
}

// aniKinoGroupInfo 仅在服务端返回完整的原生剧集组响应时启用此协议，普通 Emby 继续走神医助手。
func (c *Client) aniKinoGroupInfo(ctx context.Context, client *http.Client, src model.MediaSource, id string) (model.EmbyEpisodeGroupInfo, bool) {
	var result struct {
		Groups         []model.TMDBEpisodeGroup
		CurrentGroupID *string
		UsesLocalFile  bool
		TMDBID         int
	}
	if err := c.getJSON(ctx, client, src, "/AniKino/Items/"+url.PathEscape(id)+"/EpisodeGroups", &result); err != nil || result.CurrentGroupID == nil || result.Groups == nil {
		return model.EmbyEpisodeGroupInfo{}, false
	}
	current := *result.CurrentGroupID
	if result.UsesLocalFile {
		current = model.LocalEpisodeGroupID
	}
	return model.EmbyEpisodeGroupInfo{Supported: true, ProviderKey: "AniKino", CurrentGroupID: current, TMDBID: result.TMDBID, Groups: result.Groups}, true
}

// GetEpisodeGroupInfo 检测 Emby 服务器是否支持神医助手剧集组外部 ID，并返回当前剧集组 ID 与 TMDB ID。
func (c *Client) GetEpisodeGroupInfo(ctx context.Context, src model.MediaSource, itemID string) (model.EmbyEpisodeGroupInfo, error) {
	var out model.EmbyEpisodeGroupInfo
	if err := c.ensureReady(ctx, &src); err != nil {
		return out, err
	}
	if !c.IsAdministrator(ctx, src) {
		return out, errors.New("当前账号没有服务端管理员权限")
	}
	id := strings.TrimSpace(itemID)
	if id == "" {
		return out, errors.New("作品 ID 不能为空")
	}
	httpClient := BuildHTTPClient(src)
	if native, ok := c.aniKinoGroupInfo(ctx, httpClient, src, id); ok {
		return native, nil
	}
	providerKey := c.detectEpisodeGroupProviderKey(ctx, httpClient, src, id)

	var item struct {
		ProviderIds map[string]string `json:"ProviderIds"`
	}
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/Users/%s/Items/%s", url.PathEscape(src.UserID), url.PathEscape(id)), &item); err != nil {
		return out, err
	}
	for k, v := range item.ProviderIds {
		if strings.EqualFold(k, "Tmdb") {
			if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && parsed > 0 {
				out.TMDBID = parsed
			}
		}
		if providerKey == "" {
			kLow := strings.ToLower(k)
			if strings.Contains(kLow, "episodegroup") || strings.Contains(kLow, "episode_group") || strings.Contains(kLow, "tmdbeg") {
				providerKey = k
			}
		}
	}
	if providerKey != "" {
		out.Supported = true
		out.ProviderKey = providerKey
		for k, v := range item.ProviderIds {
			if strings.EqualFold(k, providerKey) {
				out.CurrentGroupID = strings.TrimSpace(v)
				break
			}
		}
	}
	return out, nil
}

// SetEpisodeGroup 通过神医助手（StrmAssistant）注册的外部 ID 字段写入 TMDB 剧集组 ID 并触发 Emby 强制刷新。
func (c *Client) SetEpisodeGroup(ctx context.Context, src model.MediaSource, itemID, episodeGroupID string) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有服务端管理员权限，无法修改剧集组")
	}
	id := strings.TrimSpace(itemID)
	if id == "" {
		return errors.New("作品 ID 不能为空")
	}
	httpClient := BuildHTTPClient(src)
	// AniKino 直接使用剧集组接口，由服务端读取媒体目录或下载 JSON，避免写入无关的 ProviderIds。
	cleanGroupID := strings.TrimSpace(episodeGroupID)
	useFile := cleanGroupID == model.LocalEpisodeGroupID
	custom := false
	if useFile {
		cleanGroupID = ""
	} else {
		var err error
		cleanGroupID, custom, err = scraper.NormalizeEpisodeGroupReference(cleanGroupID)
		if err != nil {
			return err
		}
	}
	if _, ok := c.aniKinoGroupInfo(ctx, httpClient, src, id); ok {
		payload := map[string]any{"GroupId": cleanGroupID, "UseLocalFile": useFile}
		client := *httpClient
		client.Timeout = 2 * time.Minute
		return c.sendJSONDecode(ctx, &client, src, http.MethodPut, "/AniKino/Items/"+url.PathEscape(id)+"/EpisodeGroups", payload, nil)
	}
	if custom || useFile {
		return errors.New("当前服务器未提供 AniKino 剧集组接口，无法应用 JSON 文件")
	}
	providerKey := c.detectEpisodeGroupProviderKey(ctx, httpClient, src, id)
	if providerKey == "" {
		return errors.New("未在 Emby 服务端检测到神医助手（StrmAssistant）的 TMDB 剧集组字段，请先在插件中开启「支持剧集组刮削 TMDB」")
	}

	var rawItem map[string]any
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/Users/%s/Items/%s", url.PathEscape(src.UserID), url.PathEscape(id)), &rawItem); err != nil {
		return fmt.Errorf("读取服务端剧集元数据失败：%w", err)
	}
	pids, _ := rawItem["ProviderIds"].(map[string]any)
	if pids == nil {
		pids = make(map[string]any)
	}
	// 先清理大小写不同但同名的旧键，避免重复
	for k := range pids {
		if strings.EqualFold(k, providerKey) && k != providerKey {
			delete(pids, k)
		}
	}
	if cleanGroupID == "" {
		delete(pids, providerKey)
	} else {
		pids[providerKey] = cleanGroupID
		// 按神医助手插件说明，使用 TMDB 剧集组时确保原生 DisplayOrder 为空（默认），避免排序冲突
		rawItem["DisplayOrder"] = ""
	}
	rawItem["ProviderIds"] = pids

	if err := c.postJSONDecode(ctx, httpClient, src, "/Items/"+url.PathEscape(id), rawItem, nil); err != nil {
		return fmt.Errorf("保存剧集组 ID 失败：%w", err)
	}
	return c.RefreshItem(ctx, src, id, true, true)
}

// postJSONDecode 保留现有 Emby POST 操作的调用方式。
func (c *Client) postJSONDecode(ctx context.Context, httpClient *http.Client, src model.MediaSource, reqPath string, payload any, out any) error {
	return c.sendJSONDecode(ctx, httpClient, src, http.MethodPost, reqPath, payload, out)
}

// sendJSONDecode 复用已配置的服务端请求与错误处理，支持原生剧集组的 PUT 方法。
func (c *Client) sendJSONDecode(ctx context.Context, httpClient *http.Client, src model.MediaSource, method, reqPath string, payload any, out any) error {
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := newAPIRequest(ctx, method, src, reqPath, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))}
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// UploadLibraryPrimaryImage 上传并替换 Emby / Jellyfin 指定媒体库的 Primary 封面图（需管理员权限）。
// Emby / Jellyfin 规范要求请求体为图片二进制数据的标准 Base64 编码字符串，Content-Type 为对应图片 MIME。
func (c *Client) UploadLibraryPrimaryImage(ctx context.Context, src model.MediaSource, libraryID string, imageBytes []byte, contentType string) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有服务端管理员权限，无法更换媒体库封面")
	}
	libID := strings.TrimSpace(libraryID)
	if libID == "" {
		return errors.New("媒体库 ID 不能为空")
	}
	if len(imageBytes) == 0 {
		return errors.New("封面图片数据不能为空")
	}
	const maxImageBytes = 15 * 1024 * 1024
	if len(imageBytes) > maxImageBytes {
		return errors.New("封面图片过大，请控制在 15MB 以内")
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	switch ct {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
	case "image/jpg":
		ct = "image/jpeg"
	default:
		ct = "image/jpeg"
	}

	encoded := base64.StdEncoding.EncodeToString(imageBytes)
	path := fmt.Sprintf("/Items/%s/Images/Primary", url.PathEscape(libID))
	req, err := newAPIRequest(ctx, http.MethodPost, src, path, strings.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", ct)

	httpClient := BuildHTTPClient(src)
	httpClient.Timeout = 30 * time.Second
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("上传封面图片失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("服务端拒绝更换封面（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(raw)))}
	}
	return nil
}

// GetLibraryScanProgress 查询 Emby / Jellyfin 服务端媒体库扫描进度。
// 优先读取 /Library/VirtualFolders 中对应库的 RefreshStatus 与 RefreshProgress，兜底查询 /ScheduledTasks。
func (c *Client) GetLibraryScanProgress(ctx context.Context, src model.MediaSource, libraryID string) (model.LibraryScanProgress, error) {
	out := model.LibraryScanProgress{
		SourceID:  src.ID,
		LibraryID: libraryID,
		Progress:  -1,
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return out, err
	}
	httpClient := BuildHTTPClient(src)
	libID := strings.TrimSpace(libraryID)

	// 1. 优先查 /Library/VirtualFolders 获取单个媒体库的精确扫描状态与进度（Emby/Jellyfin 均原生支持）
	var folders []struct {
		ItemID          string   `json:"ItemId"`
		Name            string   `json:"Name"`
		RefreshStatus   string   `json:"RefreshStatus"`
		RefreshProgress *float64 `json:"RefreshProgress"`
	}
	if err := c.getJSON(ctx, httpClient, src, "/Library/VirtualFolders", &folders); err == nil {
		for _, f := range folders {
			if libID != "" && !strings.EqualFold(f.ItemID, libID) {
				continue
			}
			statusLow := strings.ToLower(strings.TrimSpace(f.RefreshStatus))
			active := statusLow == "active" || statusLow == "running" || statusLow == "queued"
			if !active && f.RefreshProgress != nil && *f.RefreshProgress > 0 && *f.RefreshProgress < 100 {
				active = true
			}
			if active {
				out.Running = true
				if f.RefreshProgress != nil {
					pct := *f.RefreshProgress
					if pct < 0 {
						pct = 0
					} else if pct > 100 {
						pct = 100
					}
					out.Progress = pct
					out.Message = fmt.Sprintf("正在扫描 %.0f%%", pct)
				} else {
					out.Progress = -1
					out.Message = "正在扫描媒体库..."
				}
				return out, nil
			}
		}
	}

	// 2. 兜底查 /ScheduledTasks 的全局 RefreshLibrary 计划任务进度
	var tasks []struct {
		Key                       string   `json:"Key"`
		Name                      string   `json:"Name"`
		State                     string   `json:"State"`
		CurrentProgressPercentage *float64 `json:"CurrentProgressPercentage"`
	}
	if err := c.getJSON(ctx, httpClient, src, "/ScheduledTasks", &tasks); err != nil {
		return out, err
	}
	for _, tk := range tasks {
		keyMatch := strings.EqualFold(tk.Key, "RefreshLibrary")
		nameLow := strings.ToLower(tk.Name)
		nameMatch := strings.Contains(nameLow, "scan media library") || strings.Contains(tk.Name, "扫描媒体库")
		if !keyMatch && !nameMatch {
			continue
		}
		if strings.EqualFold(tk.State, "Running") {
			out.Running = true
			if tk.CurrentProgressPercentage != nil {
				pct := *tk.CurrentProgressPercentage
				if pct < 0 {
					pct = 0
				} else if pct > 100 {
					pct = 100
				}
				out.Progress = pct
				out.Message = fmt.Sprintf("正在扫描 %.0f%%", pct)
			} else {
				out.Progress = -1
				out.Message = "正在扫描媒体库..."
			}
			return out, nil
		}
	}
	return out, nil
}

// SetPlayed 在 Emby / Jellyfin 服务端标记作品或单集为已看 / 未看。
