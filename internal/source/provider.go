package source

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/wushuo894/ani-kino/internal/model"
)

// Provider 是所有媒体库播放源（Emby / Jellyfin / Plex / ANI-RSS / Local 等）的统一基础接口。
type Provider interface {
	// Types 返回该适配器支持的播放源类型列表（如 []string{"emby", "jellyfin"}）。
	Types() []string
	// TestConnection 验证连通性与认证凭据，返回补全元信息后的源配置。
	TestConnection(ctx context.Context, src model.MediaSource) (model.MediaSource, error)
	// ListItems 列出该播放源下的媒体条目。
	ListItems(ctx context.Context, src model.MediaSource) ([]model.MediaItem, error)
	// GetPlayDetail 获取指定作品的完整详情与剧集列表。
	GetPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error)
}

// ShelfProvider 可选能力：支持首页分类书架与二级媒体库完整列表。
type ShelfProvider interface {
	ListHomeShelves(ctx context.Context, src model.MediaSource) ([]model.MediaShelf, error)
	ListShelfItems(ctx context.Context, src model.MediaSource, shelfID string) ([]model.MediaItem, error)
}

// SearchProvider 可选能力：支持服务端全库关键字搜索。
type SearchProvider interface {
	SearchItems(ctx context.Context, src model.MediaSource, keyword string) ([]model.MediaItem, error)
}

// FavoriteProvider 可选能力：支持服务端原生收藏（如 Emby / Jellyfin）。
type FavoriteProvider interface {
	SetFavorite(ctx context.Context, src model.MediaSource, itemID string, favorite bool) error
}

// HistoryProvider 可选能力：支持服务端原生继续观看与观看记录同步/清除。
type HistoryProvider interface {
	ListContinueWatching(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error)
	ListWatchHistory(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error)
	ClearWatchHistory(ctx context.Context, src model.MediaSource, itemID string) error
}

// PlaybackReporter 可选能力：支持向服务端上报播放中进度、结束进度与已看状态。
type PlaybackReporter interface {
	SetPlayed(ctx context.Context, src model.MediaSource, itemID, episodeID string, played bool) error
	ReportProgress(ctx context.Context, src model.MediaSource, epID string, posSec, durSec float64, completed bool) error
	ReportStopped(ctx context.Context, src model.MediaSource, epID string, posSec, durSec float64, completed bool) error
}

// Registry 统一管理所有已注册的媒体源适配器，屏蔽上层对具体源类型的硬编码 switch。
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

// NewRegistry 创建媒体源适配器注册表。
func NewRegistry(providers ...Provider) *Registry {
	r := &Registry{providers: make(map[string]Provider)}
	for _, p := range providers {
		r.Register(p)
	}
	return r
}

// Register 注册一个播放源适配器。
func (r *Registry) Register(p Provider) {
	if p == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range p.Types() {
		key := strings.ToLower(strings.TrimSpace(t))
		if key != "" {
			r.providers[key] = p
		}
	}
}

// Get 按播放源类型获取对应的适配器。
func (r *Registry) Get(sourceType string) (Provider, error) {
	r.mu.RLock()
	p, ok := r.providers[strings.ToLower(strings.TrimSpace(sourceType))]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("不支持的播放源类型：%s", sourceType)
	}
	return p, nil
}

// AsShelf 返回支持书架/二级媒体库能力的适配器。
func (r *Registry) AsShelf(sourceType string) (ShelfProvider, bool) {
	p, err := r.Get(sourceType)
	if err != nil {
		return nil, false
	}
	sp, ok := p.(ShelfProvider)
	return sp, ok
}

// AsSearch 返回支持服务端搜索能力的适配器。
func (r *Registry) AsSearch(sourceType string) (SearchProvider, bool) {
	p, err := r.Get(sourceType)
	if err != nil {
		return nil, false
	}
	sp, ok := p.(SearchProvider)
	return sp, ok
}

// AsFavorite 返回支持服务端原生收藏能力的适配器。
func (r *Registry) AsFavorite(sourceType string) (FavoriteProvider, bool) {
	p, err := r.Get(sourceType)
	if err != nil {
		return nil, false
	}
	fp, ok := p.(FavoriteProvider)
	return fp, ok
}

// AsHistory 返回支持服务端观看记录能力的适配器。
func (r *Registry) AsHistory(sourceType string) (HistoryProvider, bool) {
	p, err := r.Get(sourceType)
	if err != nil {
		return nil, false
	}
	hp, ok := p.(HistoryProvider)
	return hp, ok
}

// AsReporter 返回支持播放进度与已看状态上报的适配器。
func (r *Registry) AsReporter(sourceType string) (PlaybackReporter, bool) {
	p, err := r.Get(sourceType)
	if err != nil {
		return nil, false
	}
	rp, ok := p.(PlaybackReporter)
	return rp, ok
}
