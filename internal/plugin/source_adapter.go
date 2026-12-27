package plugin

import (
	"context"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// SourceAdapter 将 type=="source" 的 JS 插件适配为标准 source.Provider 及其可选能力接口。
type SourceAdapter struct {
	manifest   model.PluginManifest
	runtime    *Runtime
	sourceType string
	caps       map[string]bool
}

// NewSourceAdapter 创建插件媒体源适配器。
func NewSourceAdapter(manifest model.PluginManifest, rt *Runtime) *SourceAdapter {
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
		runtime:    rt,
		sourceType: st,
		caps:       caps,
	}
}

func (a *SourceAdapter) Types() []string {
	return []string{a.sourceType}
}

// HasCapability 按 plugin.json 的 capabilities 声明与实际导出函数双重校验能力可用性。
func (a *SourceAdapter) HasCapability(cap string) bool {
	k := strings.ToLower(strings.TrimSpace(cap))
	if !a.caps[k] {
		return false
	}
	switch k {
	case "shelf":
		return a.runtime.HasFunction("listHomeShelves")
	case "search":
		return a.runtime.HasFunction("searchItems")
	case "favorite":
		return a.runtime.HasFunction("setFavorite")
	case "history":
		return a.runtime.HasFunction("listContinueWatching") || a.runtime.HasFunction("listWatchHistory")
	case "progress":
		return a.runtime.HasFunction("reportProgress") || a.runtime.HasFunction("reportStopped") || a.runtime.HasFunction("setPlayed")
	case "count":
		return a.runtime.HasFunction("countItems")
	case "resolve":
		return a.runtime.HasFunction("resolveStream")
	case "imageheaders":
		return a.runtime.HasFunction("getImageHeaders")
	case "download":
		return true
	default:
		return true
	}
}

func (a *SourceAdapter) IsOnline(src model.MediaSource) bool {
	if a.runtime.HasFunction("isOnline") {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var ok bool
		if err := a.runtime.Call(ctx, "isOnline", &ok, src); err == nil {
			return ok
		}
	}
	return strings.TrimSpace(src.URL) != "" && (src.Token != "" || src.APIKey != "" || src.Username != "")
}

func (a *SourceAdapter) TestConnection(ctx context.Context, src model.MediaSource) (model.MediaSource, error) {
	var updated model.MediaSource
	if err := a.runtime.Call(ctx, "testConnection", &updated, src); err != nil {
		return src, err
	}
	// 保留宿主关键字段，避免插件仅返回部分字段时丢失配置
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
	return updated, nil
}

func (a *SourceAdapter) ListItems(ctx context.Context, src model.MediaSource) ([]model.MediaItem, error) {
	var items []model.MediaItem
	if err := a.runtime.Call(ctx, "listItems", &items, src); err != nil {
		return nil, err
	}
	for i := range items {
		a.normalizeItem(src, &items[i])
	}
	return items, nil
}

func (a *SourceAdapter) GetPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	var detail model.PlayDetail
	if err := a.runtime.Call(ctx, "getPlayDetail", &detail, src, itemID); err != nil {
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
	var shelves []model.MediaShelf
	if err := a.runtime.Call(ctx, "listHomeShelves", &shelves, src); err != nil {
		return nil, err
	}
	for i := range shelves {
		if shelves[i].SourceID == "" {
			shelves[i].SourceID = src.ID
		}
		for j := range shelves[i].Items {
			a.normalizeItem(src, &shelves[i].Items[j])
		}
	}
	return shelves, nil
}

func (a *SourceAdapter) ListShelfItems(ctx context.Context, src model.MediaSource, shelfID string) ([]model.MediaItem, error) {
	var items []model.MediaItem
	if err := a.runtime.Call(ctx, "listShelfItems", &items, src, shelfID); err != nil {
		return nil, err
	}
	for i := range items {
		a.normalizeItem(src, &items[i])
	}
	return items, nil
}

func (a *SourceAdapter) SearchItems(ctx context.Context, src model.MediaSource, keyword string) ([]model.MediaItem, error) {
	var items []model.MediaItem
	if err := a.runtime.Call(ctx, "searchItems", &items, src, keyword); err != nil {
		return nil, err
	}
	for i := range items {
		a.normalizeItem(src, &items[i])
	}
	return items, nil
}

func (a *SourceAdapter) SetFavorite(ctx context.Context, src model.MediaSource, itemID string, favorite bool) error {
	return a.runtime.Call(ctx, "setFavorite", nil, src, itemID, favorite)
}

func (a *SourceAdapter) ListContinueWatching(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	var items []model.ContinueWatchingItem
	if err := a.runtime.Call(ctx, "listContinueWatching", &items, src, limit); err != nil {
		return nil, err
	}
	for i := range items {
		a.normalizeItem(src, &items[i].Item)
	}
	return items, nil
}

func (a *SourceAdapter) ListWatchHistory(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	if !a.runtime.HasFunction("listWatchHistory") {
		return a.ListContinueWatching(ctx, src, limit)
	}
	var items []model.ContinueWatchingItem
	if err := a.runtime.Call(ctx, "listWatchHistory", &items, src, limit); err != nil {
		return nil, err
	}
	for i := range items {
		a.normalizeItem(src, &items[i].Item)
	}
	return items, nil
}

func (a *SourceAdapter) ClearWatchHistory(ctx context.Context, src model.MediaSource, itemID string) error {
	if !a.runtime.HasFunction("clearWatchHistory") {
		return nil
	}
	return a.runtime.Call(ctx, "clearWatchHistory", nil, src, itemID)
}

func (a *SourceAdapter) SetPlayed(ctx context.Context, src model.MediaSource, itemID, episodeID string, played bool) error {
	if !a.runtime.HasFunction("setPlayed") {
		return nil
	}
	return a.runtime.Call(ctx, "setPlayed", nil, src, itemID, episodeID, played)
}

func (a *SourceAdapter) ReportProgress(ctx context.Context, src model.MediaSource, epID string, posSec, durSec float64, completed bool) error {
	if !a.runtime.HasFunction("reportProgress") {
		return nil
	}
	return a.runtime.Call(ctx, "reportProgress", nil, src, epID, posSec, durSec, completed)
}

func (a *SourceAdapter) ReportStopped(ctx context.Context, src model.MediaSource, epID string, posSec, durSec float64, completed bool) error {
	if a.runtime.HasFunction("reportStopped") {
		return a.runtime.Call(ctx, "reportStopped", nil, src, epID, posSec, durSec, completed)
	}
	if a.runtime.HasFunction("reportProgress") {
		return a.runtime.Call(ctx, "reportProgress", nil, src, epID, posSec, durSec, completed)
	}
	return nil
}

func (a *SourceAdapter) CountItems(ctx context.Context, src model.MediaSource) (int, error) {
	var count int
	if err := a.runtime.Call(ctx, "countItems", &count, src); err != nil {
		return 0, err
	}
	return count, nil
}

func (a *SourceAdapter) ResolveStream(ctx context.Context, src model.MediaSource, itemID, episodeID string) (*model.ResolvedStream, error) {
	var resolved model.ResolvedStream
	if err := a.runtime.Call(ctx, "resolveStream", &resolved, src, itemID, episodeID); err != nil {
		return nil, err
	}
	return &resolved, nil
}

func (a *SourceAdapter) ImageHeaders(src model.MediaSource, imageURL string) map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var hdrs map[string]string
	if err := a.runtime.Call(ctx, "getImageHeaders", &hdrs, src, imageURL); err != nil {
		return nil
	}
	return hdrs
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
