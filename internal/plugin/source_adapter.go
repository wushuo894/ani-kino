package plugin

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const imageHeaderCacheTTL = 30 * time.Second

type cachedImageHeader struct {
	headers   map[string]string
	expiresAt time.Time
}

// SourceAdapter 将 type=="source" 的 JS 插件适配为标准 source.Provider 及其可选能力接口。
// 采用懒加载策略：启动阶段不实例化 goja 虚拟机，仅在首次实际请求该播放源时初始化，显著降低启动耗时与空闲内存。
type SourceAdapter struct {
	manifest   model.PluginManifest
	pluginDir  string
	imageProxy ImageProxyFunc
	sourceType string
	caps       map[string]bool
	kv         *runtimeKV

	playlistMu      sync.Mutex
	playlistRefresh map[string]time.Time
	rtMu            sync.Mutex
	runtime         *Runtime

	hdrMu    sync.RWMutex
	hdrCache map[string]cachedImageHeader
}

// NewSourceAdapter 创建懒加载插件媒体源适配器。
func NewSourceAdapter(manifest model.PluginManifest, pluginDir string, imageProxy ImageProxyFunc) *SourceAdapter {
	st := strings.ToLower(strings.TrimSpace(manifest.SourceType))
	if st == "" {
		st = strings.ToLower(strings.TrimSpace(manifest.ID))
	}
	caps := make(map[string]bool, len(manifest.Capabilities))
	for _, c := range manifest.Capabilities {
		k := strings.ToLower(strings.TrimSpace(c))
		if k != "" {
			caps[k] = true
		}
	}
	return &SourceAdapter{
		manifest:   manifest,
		pluginDir:  pluginDir,
		imageProxy: imageProxy,
		sourceType: st,
		caps:       caps,
		kv:         newRuntimeKV(pluginDir),
		hdrCache:   make(map[string]cachedImageHeader),
	}
}

func (a *SourceAdapter) ensureRuntime() (*Runtime, error) {
	a.rtMu.Lock()
	defer a.rtMu.Unlock()
	if a.runtime != nil {
		return a.runtime, nil
	}
	rt, err := newRuntime(context.Background(), a.manifest, a.pluginDir, a.imageProxy, a.kv)
	if err != nil {
		return nil, err
	}
	a.runtime = rt
	return rt, nil
}

func (a *SourceAdapter) loadedRuntime() *Runtime {
	a.rtMu.Lock()
	rt := a.runtime
	a.rtMu.Unlock()
	return rt
}

func (a *SourceAdapter) Types() []string {
	return []string{a.sourceType}
}

// HasCapability 按 plugin.json 的 capabilities 声明校验能力；若 VM 已加载则进一步校验对应导出函数。
func (a *SourceAdapter) HasCapability(cap string) bool {
	k := strings.ToLower(strings.TrimSpace(cap))
	if a.usesIPTVIndex() {
		// 官方 IPTV 的目录、搜索和播放能力由宿主索引提供。
		switch k {
		case "shelf", "search", "count", "resolve", "shelfpaging", "shelfkeyword", "shelfrandom", "worksummary":
			return true
		}
	}
	if !a.caps[k] {
		return false
	}
	rt := a.loadedRuntime()
	if rt == nil {
		// VM 尚未懒加载时直接信任 manifest 声明，避免仅能力探测就唤醒 JS 虚拟机
		return true
	}
	switch k {
	case "shelf":
		return rt.HasFunction("listHomeShelves")
	case "shelfpaging":
		return rt.HasFunction("listShelfItemsPage")
	case "shelfcollections":
		return rt.HasFunction("listShelfCollections") && rt.HasFunction("listScopedCollectionPage")
	case "shelffolders":
		return rt.HasFunction("browseShelfFolder")
	case "shelffilters", "shelfkeyword":
		return rt.HasFunction("queryShelfPage")
	case "shelfrandom":
		return rt.HasFunction("listRandomShelfItems")
	case "workidentity":
		return rt.HasFunction("findWorksByID")
	case "worksummary":
		return rt.HasFunction("getWorkSummary")
	case "workcollection":
		return rt.HasFunction("listWorkCollection")
	case "similaritems":
		return rt.HasFunction("listSimilarItems")
	case "search", "boundedsearch":
		return rt.HasFunction("searchItems")
	case "favorite":
		return rt.HasFunction("setFavorite")
	case "shelfresume":
		return rt.HasFunction("listShelfResumePage")
	case "history":
		return rt.HasFunction("listContinueWatching") || rt.HasFunction("listWatchHistory")
	case "hidefromresume":
		return rt.HasFunction("hideFromResume")
	case "progress":
		return rt.HasFunction("reportProgress") || rt.HasFunction("reportStopped") || rt.HasFunction("setPlayed")
	case "count":
		return rt.HasFunction("countItems")
	case "resolve":
		return rt.HasFunction("resolveStream")
	case "imageheaders":
		return rt.HasFunction("getImageHeaders")
	case "episodepaging":
		return rt.HasFunction("getEpisodePage") && rt.HasFunction("getEpisodeByID")
	case "download":
		return true
	default:
		return true
	}
}

// IsOnline 快速判断播放源是否已具备可用凭据；若 VM 尚未启动则走纯 Go 快路径，避免列表页唤醒所有插件 VM。
func (a *SourceAdapter) IsOnline(src model.MediaSource) bool {
	if a.usesIPTVIndex() {
		return strings.TrimSpace(src.URL) != ""
	}
	if rt := a.loadedRuntime(); rt != nil && rt.HasFunction("isOnline") {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var ok bool
		if err := rt.Call(ctx, "isOnline", &ok, src); err == nil {
			return ok
		}
	}
	return hasSourceCredentials(src)
}

// hasSourceCredentials 在没有自定义校验结果时使用本机保存的登录信息。
func hasSourceCredentials(src model.MediaSource) bool {
	return strings.TrimSpace(src.URL) != "" && (src.Token != "" || src.APIKey != "" || src.Username != "")
}

// ReadSourceStatistics 为单次统计使用独立 VM，避免同类插件中离线的来源占用其他来源的统计队列。
func (a *SourceAdapter) ReadSourceStatistics(ctx context.Context, src model.MediaSource) (bool, *int, error) {
	if a.usesIPTVIndex() {
		if strings.TrimSpace(src.URL) == "" {
			return false, nil, nil
		}
		count, err := a.CountItems(ctx, src)
		if err != nil {
			return true, nil, err
		}
		return true, &count, nil
	}
	if !a.caps["count"] {
		return a.IsOnline(src), nil, nil
	}

	online := hasSourceCredentials(src)
	rt, err := newRuntime(ctx, a.manifest, a.pluginDir, a.imageProxy, a.kv)
	if err != nil {
		return online, nil, err
	}
	if rt.HasFunction("isOnline") {
		var verified bool
		if err := rt.Call(ctx, "isOnline", &verified, src); err == nil {
			online = verified
		}
	}
	if !online || !rt.HasFunction("countItems") {
		return online, nil, ctx.Err()
	}

	var count int
	if err := rt.Call(ctx, "countItems", &count, src); err != nil {
		return online, nil, err
	}
	return online, &count, nil
}

func (a *SourceAdapter) TestConnection(ctx context.Context, src model.MediaSource) (model.MediaSource, error) {
	if a.usesIPTVIndex() {
		db, _, err := a.openIPTVIndex(ctx, src, false)
		if err != nil {
			return src, err
		}
		db.Close()
		src.Online = true
		return src, nil
	}
	rt, err := a.ensureRuntime()
	if err != nil {
		return src, err
	}
	var updated model.MediaSource
	if err := rt.Call(ctx, "testConnection", &updated, src); err != nil {
		return src, err
	}
	if updated.ID == "" {
		updated.ID = src.ID
	}
	if updated.Type == "" {
		updated.Type = src.Type
	}
	if updated.Name == "" {
		updated.Name = src.Name
	}
	if updated.URL == "" {
		updated.URL = src.URL
	}
	if updated.Username == "" {
		updated.Username = src.Username
	}
	if updated.Password == "" {
		updated.Password = src.Password
	}
	if updated.ProxyURL == "" {
		updated.ProxyURL = src.ProxyURL
	}
	if len(updated.Extra) == 0 && len(src.Extra) > 0 {
		updated.Extra = src.Extra
	}
	updated.SkipTLSVerify = src.SkipTLSVerify
	updated.Hidden = src.Hidden
	updated.Online = true
	// 登录凭据可能已刷新，清理图片头缓存
	a.invalidateHeaderCache(updated.ID)
	return updated, nil
}

// GetEpisodePage 读取分页播放源的下一批分集。
func (a *SourceAdapter) GetEpisodePage(ctx context.Context, src model.MediaSource, itemID string, start int) (model.EpisodePage, error) {
	out := model.EpisodePage{Episodes: []model.EpisodeItem{}}
	rt, err := a.ensureRuntime()
	if err != nil {
		return out, err
	}
	err = rt.Call(ctx, "getEpisodePage", &out, src, itemID, start)
	for i := range out.Episodes {
		if out.Episodes[i].Subtitles == nil {
			out.Episodes[i].Subtitles = []model.SubtitleTrack{}
		}
	}
	return out, err
}

// GetEpisodeByID 直接定位指定文件，无需遍历前面的分集页。
func (a *SourceAdapter) GetEpisodeByID(ctx context.Context, src model.MediaSource, itemID, episodeID, title string) (model.EpisodeItem, error) {
	out := model.EpisodeItem{Subtitles: []model.SubtitleTrack{}}
	rt, err := a.ensureRuntime()
	if err != nil {
		return out, err
	}
	err = rt.Call(ctx, "getEpisodeByID", &out, src, itemID, episodeID, title)
	return out, err
}

func (a *SourceAdapter) GetPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	if a.usesIPTVIndex() {
		return a.getIPTVPlayDetail(ctx, src, itemID)
	}
	rt, err := a.ensureRuntime()
	if err != nil {
		return nil, err
	}
	var detail model.PlayDetail
	if err := rt.Call(ctx, "getPlayDetail", &detail, src, itemID); err != nil {
		return nil, err
	}
	a.normalizeItem(src, &detail.Item)
	for i := range detail.Episodes {
		if detail.Episodes[i].ItemID == "" {
			detail.Episodes[i].ItemID = detail.Item.ID
		}
	}
	return &detail, nil
}

func (a *SourceAdapter) ListHomeShelves(ctx context.Context, src model.MediaSource) ([]model.MediaShelf, error) {
	if a.usesIPTVIndex() {
		return a.listIPTVShelves(ctx, src)
	}
	rt, err := a.ensureRuntime()
	if err != nil {
		return nil, err
	}
	var shelves []model.MediaShelf
	if err := rt.Call(ctx, "listHomeShelves", &shelves, src); err != nil {
		return nil, err
	}
	for i := range shelves {
		shelves[i].SourceType = src.Type
		if shelves[i].Items == nil {
			shelves[i].Items = []model.MediaItem{}
		}
		shelves[i].NativePaging = a.HasCapability("shelfPaging")
		shelves[i].NativeRandom = a.HasCapability("shelfRandom")
		shelves[i].NativeFilters = a.HasCapability("shelfFilters")
		shelves[i].NativeKeyword = a.HasCapability("shelfKeyword")
		shelves[i].NativeCollections = a.HasCapability("shelfCollections")
		shelves[i].NativeFolders = a.HasCapability("shelfFolders")
		if shelves[i].SourceID == "" {
			shelves[i].SourceID = src.ID
		}
		for j := range shelves[i].Items {
			a.normalizeItem(src, &shelves[i].Items[j])
		}
	}
	return shelves, nil
}

// ListShelfItemsPage 将插件返回的加入日期分页接入应用的媒体库网格。
func (a *SourceAdapter) ListShelfItemsPage(ctx context.Context, src model.MediaSource, shelfID string, ascending bool, start int) (model.MediaShelfPage, error) {
	if a.usesIPTVIndex() {
		return a.queryIPTVItems(ctx, src, shelfID, "", start, iptvPageSize, ascending, false)
	}
	var page model.MediaShelfPage
	rt, err := a.ensureRuntime()
	if err != nil {
		return page, err
	}
	if err := rt.Call(ctx, "listShelfItemsPage", &page, src, shelfID, ascending, start); err != nil {
		return page, err
	}
	for i := range page.Items {
		a.normalizeItem(src, &page.Items[i])
	}
	return page, nil
}

// BrowseShelfFolder reads one page of child entries from plugins with directory paging.
func (a *SourceAdapter) BrowseShelfFolder(ctx context.Context, src model.MediaSource, shelfID, folderID string, start int) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{Entries: []model.FolderEntry{}}
	rt, err := a.ensureRuntime()
	if err != nil {
		return out, err
	}
	if err := rt.Call(ctx, "browseShelfFolder", &out, src, shelfID, folderID, start); err != nil {
		return out, err
	}
	for i := range out.Entries {
		if item := out.Entries[i].Item; item != nil {
			a.normalizeItem(src, item)
			out.Entries[i].PosterURL = item.PosterURL
		}
	}
	return out, nil
}

// ListShelfCollections loads only collections the plugin can verify against one media library.
func (a *SourceAdapter) ListShelfCollections(ctx context.Context, src model.MediaSource, shelfID, keyword string, start int) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{Entries: []model.FolderEntry{}}
	rt, err := a.ensureRuntime()
	if err != nil {
		return out, err
	}
	err = rt.Call(ctx, "listShelfCollections", &out, src, shelfID, keyword, start)
	return out, err
}

// ListScopedCollectionPage keeps the library scope explicit while browsing collection members.
func (a *SourceAdapter) ListScopedCollectionPage(ctx context.Context, src model.MediaSource, shelfID, collectionID, keyword string, start int) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	rt, err := a.ensureRuntime()
	if err != nil {
		return out, err
	}
	if err := rt.Call(ctx, "listScopedCollectionPage", &out, src, shelfID, collectionID, keyword, start); err != nil {
		return out, err
	}
	for i := range out.Items {
		a.normalizeItem(src, &out.Items[i])
		out.Items[i].LibraryID = shelfID
	}
	return out, nil
}

// QueryShelfPage sends shelf filters to plugins that can apply them before pagination.
func (a *SourceAdapter) QueryShelfPage(ctx context.Context, src model.MediaSource, shelfID string, ascending bool, start int, filter model.ShelfFilter) (model.MediaShelfPage, error) {
	return a.QueryShelfBrowsePage(ctx, src, shelfID, ascending, start, filter, "")
}

// QueryShelfBrowsePage 向支持浏览会话的插件转发会话标识。
func (a *SourceAdapter) QueryShelfBrowsePage(ctx context.Context, src model.MediaSource, shelfID string, ascending bool, start int, filter model.ShelfFilter, session string) (model.MediaShelfPage, error) {
	if a.usesIPTVIndex() {
		return a.queryIPTVItems(ctx, src, shelfID, filter.Keyword, start, iptvPageSize, ascending, false)
	}
	var page model.MediaShelfPage
	rt, err := a.ensureRuntime()
	if err != nil {
		return page, err
	}
	if err := rt.Call(ctx, "queryShelfPage", &page, src, shelfID, ascending, start, filter, session); err != nil {
		return page, err
	}
	for i := range page.Items {
		a.normalizeItem(src, &page.Items[i])
	}
	return page, nil
}

// ListShelfResumePage 读取插件的一页续播记录，偏移由插件维护。
func (a *SourceAdapter) ListShelfResumePage(ctx context.Context, src model.MediaSource, shelfID, keyword string, start int) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	rt, err := a.ensureRuntime()
	if err != nil {
		return out, err
	}
	if err := rt.Call(ctx, "listShelfResumePage", &out, src, shelfID, keyword, start); err != nil {
		return out, err
	}
	for i := range out.Items {
		a.normalizeItem(src, &out.Items[i])
	}
	return out, nil
}

// ListRandomShelfItems 调用插件的原生随机选片方法，并限制桥接返回条数。
func (a *SourceAdapter) ListRandomShelfItems(ctx context.Context, src model.MediaSource, shelfID string, limit int) ([]model.MediaItem, error) {
	if a.usesIPTVIndex() {
		page, err := a.queryIPTVItems(ctx, src, shelfID, "", 0, limit, true, true)
		return page.Items, err
	}
	rt, err := a.ensureRuntime()
	if err != nil {
		return nil, err
	}
	var items []model.MediaItem
	if err := rt.Call(ctx, "listRandomShelfItems", &items, src, shelfID, limit); err != nil {
		return nil, err
	}
	items = items[:min(len(items), limit)]
	for i := range items {
		a.normalizeItem(src, &items[i])
	}
	return items, nil
}

func (a *SourceAdapter) SearchItems(ctx context.Context, src model.MediaSource, keyword string) ([]model.MediaItem, error) {
	return a.searchItems(ctx, src, keyword, 0)
}

// ListSimilar loads bounded recommendations when the plugin provides a dedicated endpoint.
func (a *SourceAdapter) ListSimilar(ctx context.Context, src model.MediaSource, itemID string, limit int) ([]model.MediaItem, error) {
	rt, err := a.ensureRuntime()
	if err != nil {
		return nil, err
	}
	var items []model.MediaItem
	if err := rt.Call(ctx, "listSimilarItems", &items, src, itemID, limit); err != nil {
		return nil, err
	}
	items = items[:min(len(items), limit)]
	for i := range items {
		a.normalizeItem(src, &items[i])
	}
	return items, nil
}

// ListWorkCollection loads confirmed collection members through an optional provider hook.
func (a *SourceAdapter) ListWorkCollection(ctx context.Context, src model.MediaSource, item model.MediaItem, limit int) (string, []model.MediaItem, error) {
	out := struct {
		Name  string            `json:"name"`
		Items []model.MediaItem `json:"items"`
	}{}
	rt, err := a.ensureRuntime()
	if err != nil {
		return "", nil, err
	}
	if err := rt.Call(ctx, "listWorkCollection", &out, src, item, limit); err != nil {
		return "", nil, err
	}
	out.Items = out.Items[:min(len(out.Items), limit)]
	for i := range out.Items {
		a.normalizeItem(src, &out.Items[i])
	}
	return out.Name, out.Items, nil
}

// GetWorkSummary reads one metadata record without fetching playback lines or episodes.
func (a *SourceAdapter) GetWorkSummary(ctx context.Context, src model.MediaSource, itemID string) (model.MediaItem, error) {
	if a.usesIPTVIndex() {
		db, key, err := a.openIPTVIndex(ctx, src, false)
		if err != nil {
			return model.MediaItem{}, err
		}
		defer db.Close()
		item, err := scanIPTVItem(src, db.QueryRowContext(ctx, "SELECT id, name, category, logo, line_count FROM iptv_channels WHERE playlist = ? AND id = ?", key, itemID))
		if err == nil {
			a.normalizeItem(src, &item)
		}
		return item, err
	}
	rt, err := a.ensureRuntime()
	var item model.MediaItem
	if err != nil {
		return item, err
	}
	if err := rt.Call(ctx, "getWorkSummary", &item, src, itemID); err != nil {
		return item, err
	}
	a.normalizeItem(src, &item)
	return item, nil
}

// FindWorksByID invokes an optional plugin query without loading its catalog.
func (a *SourceAdapter) FindWorksByID(ctx context.Context, src model.MediaSource, work model.WorkIdentity, limit int) ([]model.MediaItem, error) {
	rt, err := a.ensureRuntime()
	if err != nil {
		return nil, err
	}
	var items []model.MediaItem
	if err := rt.Call(ctx, "findWorksByID", &items, src, work, limit); err != nil {
		return nil, err
	}
	items = items[:min(len(items), limit)]
	for i := range items {
		a.normalizeItem(src, &items[i])
	}
	return items, nil
}

// SearchItemsLimited 支持插件将候选数下推，并在旧插件忽略参数时限制桥接结果。
func (a *SourceAdapter) SearchItemsLimited(ctx context.Context, src model.MediaSource, keyword string, limit int) ([]model.MediaItem, error) {
	return a.searchItems(ctx, src, keyword, limit)
}

func (a *SourceAdapter) searchItems(ctx context.Context, src model.MediaSource, keyword string, limit int) ([]model.MediaItem, error) {
	if a.usesIPTVIndex() {
		if limit <= 0 {
			limit = iptvPageSize
		}
		page, err := a.queryIPTVItems(ctx, src, "", keyword, 0, limit, true, false)
		return page.Items, err
	}
	rt, err := a.ensureRuntime()
	if err != nil {
		return nil, err
	}
	var items []model.MediaItem
	args := []any{src, keyword}
	if limit > 0 {
		args = append(args, limit)
	}
	if err := rt.Call(ctx, "searchItems", &items, args...); err != nil {
		return nil, err
	}
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	for i := range items {
		a.normalizeItem(src, &items[i])
	}
	return items, nil
}

func (a *SourceAdapter) SetFavorite(ctx context.Context, src model.MediaSource, itemID string, favorite bool) error {
	rt, err := a.ensureRuntime()
	if err != nil {
		return err
	}
	return rt.Call(ctx, "setFavorite", nil, src, itemID, favorite)
}

func (a *SourceAdapter) ListContinueWatching(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	rt, err := a.ensureRuntime()
	if err != nil {
		return nil, err
	}
	var items []model.ContinueWatchingItem
	if err := rt.Call(ctx, "listContinueWatching", &items, src, limit); err != nil {
		return nil, err
	}
	for i := range items {
		a.normalizeItem(src, &items[i].Item)
	}
	return items, nil
}

func (a *SourceAdapter) ListWatchHistory(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	rt, err := a.ensureRuntime()
	if err != nil {
		return nil, err
	}
	if !rt.HasFunction("listWatchHistory") {
		return a.ListContinueWatching(ctx, src, limit)
	}
	var items []model.ContinueWatchingItem
	if err := rt.Call(ctx, "listWatchHistory", &items, src, limit); err != nil {
		return nil, err
	}
	for i := range items {
		a.normalizeItem(src, &items[i].Item)
	}
	return items, nil
}

// CanClearWatchHistory 检查插件是否实现清除回调，该能力独立于读取历史的声明。
func (a *SourceAdapter) CanClearWatchHistory() bool {
	rt, err := a.ensureRuntime()
	return err == nil && rt.HasFunction("clearWatchHistory")
}

func (a *SourceAdapter) ClearWatchHistory(ctx context.Context, src model.MediaSource, itemID string) error {
	rt, err := a.ensureRuntime()
	if err != nil {
		return err
	}
	if !rt.HasFunction("clearWatchHistory") {
		return errors.New("此播放源插件不支持清除服务端观看记录")
	}
	return rt.Call(ctx, "clearWatchHistory", nil, src, itemID)
}

func (a *SourceAdapter) HideFromResume(ctx context.Context, src model.MediaSource, itemID, episodeID string) error {
	rt, err := a.ensureRuntime()
	if err != nil {
		return err
	}
	if !rt.HasFunction("hideFromResume") {
		return errors.New("此播放源插件不支持移出继续观看")
	}
	return rt.Call(ctx, "hideFromResume", nil, src, itemID, episodeID)
}

func (a *SourceAdapter) SetPlayed(ctx context.Context, src model.MediaSource, itemID, episodeID string, played bool) error {
	rt, err := a.ensureRuntime()
	if err != nil {
		return err
	}
	if !rt.HasFunction("setPlayed") {
		return nil
	}
	return rt.Call(ctx, "setPlayed", nil, src, itemID, episodeID, played)
}

func (a *SourceAdapter) ReportProgress(ctx context.Context, src model.MediaSource, epID string, posSec, durSec float64, completed bool) error {
	return a.ReportPlaybackState(ctx, src, epID, posSec, durSec, completed, "playing")
}

// CanReportPlaybackProgress 区分播放进度写入与仅能手动标记已看的插件。
func (a *SourceAdapter) CanReportPlaybackProgress() bool {
	rt, err := a.ensureRuntime()
	return err == nil && (rt.HasFunction("reportProgress") || rt.HasFunction("reportStopped"))
}

// CanReportPlaybackState 区分仅在结束时写进度和支持播放中周期写入的插件。
func (a *SourceAdapter) CanReportPlaybackState() bool {
	rt, err := a.ensureRuntime()
	return err == nil && rt.HasFunction("reportProgress")
}

// ReadPlaybackBookmark 读取插件明确提供的单集服务器进度，列表排序时间不能作为重传依据。
func (a *SourceAdapter) ReadPlaybackBookmark(ctx context.Context, src model.MediaSource, itemID, episodeID string) (model.PlaybackBookmark, error) {
	rt, err := a.ensureRuntime()
	if err != nil {
		return model.PlaybackBookmark{}, err
	}
	if !rt.HasFunction("getPlaybackBookmark") {
		return model.PlaybackBookmark{}, errors.New("播放源未提供单集服务端进度")
	}
	var bookmark *model.PlaybackBookmark
	if err := rt.Call(ctx, "getPlaybackBookmark", &bookmark, src, itemID, episodeID); err != nil {
		return model.PlaybackBookmark{}, err
	}
	if bookmark == nil {
		return model.PlaybackBookmark{}, errors.New("播放源未返回可比对的单集进度")
	}
	return *bookmark, nil
}

// ReportPlaybackState 为插件提供 playing 或 paused，旧插件可以继续忽略末尾的状态参数。
func (a *SourceAdapter) ReportPlaybackState(ctx context.Context, src model.MediaSource, epID string, posSec, durSec float64, completed bool, state string) error {
	rt, err := a.ensureRuntime()
	if err != nil {
		return err
	}
	if !rt.HasFunction("reportProgress") {
		return nil
	}
	return rt.Call(ctx, "reportProgress", nil, src, epID, posSec, durSec, completed, state)
}

func (a *SourceAdapter) ReportStopped(ctx context.Context, src model.MediaSource, epID string, posSec, durSec float64, completed bool) error {
	rt, err := a.ensureRuntime()
	if err != nil {
		return err
	}
	if rt.HasFunction("reportStopped") {
		return rt.Call(ctx, "reportStopped", nil, src, epID, posSec, durSec, completed)
	}
	if rt.HasFunction("reportProgress") {
		return rt.Call(ctx, "reportProgress", nil, src, epID, posSec, durSec, completed)
	}
	return nil
}

func (a *SourceAdapter) CountItems(ctx context.Context, src model.MediaSource) (int, error) {
	if a.usesIPTVIndex() {
		page, err := a.queryIPTVItems(ctx, src, "", "", 0, 0, true, false)
		return page.Total, err
	}
	rt, err := a.ensureRuntime()
	if err != nil {
		return 0, err
	}
	var count int
	if err := rt.Call(ctx, "countItems", &count, src); err != nil {
		return 0, err
	}
	return count, nil
}

func (a *SourceAdapter) ResolveStream(ctx context.Context, src model.MediaSource, itemID, episodeID string) (*model.ResolvedStream, error) {
	if a.usesIPTVIndex() {
		return a.resolveIPTVStream(ctx, src, itemID, episodeID)
	}
	rt, err := a.ensureRuntime()
	if err != nil {
		return nil, err
	}
	var resolved model.ResolvedStream
	if err := rt.Call(ctx, "resolveStream", &resolved, src, itemID, episodeID); err != nil {
		return nil, err
	}
	return &resolved, nil
}

// ImageHeaders 返回图片回源所需的鉴权头，按源 ID + Token 做 30 秒缓存以避免首页并发拉图争抢 JS VM 锁。
func (a *SourceAdapter) ImageHeaders(src model.MediaSource, imageURL string) map[string]string {
	cacheKey := src.ID + "|" + src.Token
	now := time.Now()
	a.hdrMu.RLock()
	if entry, ok := a.hdrCache[cacheKey]; ok && now.Before(entry.expiresAt) {
		a.hdrMu.RUnlock()
		return entry.headers
	}
	a.hdrMu.RUnlock()

	rt, err := a.ensureRuntime()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var hdrs map[string]string
	if err := rt.Call(ctx, "getImageHeaders", &hdrs, src, imageURL); err != nil {
		return nil
	}
	if len(hdrs) > 0 {
		a.hdrMu.Lock()
		a.hdrCache[cacheKey] = cachedImageHeader{
			headers:   hdrs,
			expiresAt: now.Add(imageHeaderCacheTTL),
		}
		a.hdrMu.Unlock()
	}
	return hdrs
}

func (a *SourceAdapter) invalidateHeaderCache(sourceID string) {
	a.hdrMu.Lock()
	for k := range a.hdrCache {
		if sourceID == "" || strings.HasPrefix(k, sourceID+"|") {
			delete(a.hdrCache, k)
		}
	}
	a.hdrMu.Unlock()
}

func (a *SourceAdapter) normalizeItem(src model.MediaSource, item *model.MediaItem) {
	if item.SourceID == "" {
		item.SourceID = src.ID
	}
	if item.SourceType == "" {
		item.SourceType = src.Type
	}
	if item.MediaType == "" {
		item.MediaType = model.MediaSeries
	}
}
