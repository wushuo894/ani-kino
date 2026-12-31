package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const sourceAdminCacheTTL = 5 * time.Minute

func (a *App) invalidateSourceAdminCache(sourceID string) {
	a.adminCacheMu.Lock()
	defer a.adminCacheMu.Unlock()
	if a.adminCache == nil {
		return
	}
	if sourceID == "" {
		clear(a.adminCache)
		return
	}
	for key := range a.adminCache {
		if strings.HasPrefix(key, sourceID+"\x00") {
			delete(a.adminCache, key)
		}
	}
}

// querySourcePermissions 一次性查询并缓存（5 分钟）指定播放源的管理员权限与服务端媒体下载权限。
func (a *App) querySourcePermissions(ctx context.Context, src model.MediaSource) (isAdmin bool, canDownload bool, err error) {
	if src.Type == model.SourceLocal {
		return true, false, nil
	}
	if isRemoteFSSource(src.Type) {
		return true, true, nil
	}
	if src.Type == model.SourceAniRSS {
		return false, true, nil
	}
	if src.Type != model.SourceEmby && src.Type != model.SourceJellyfin && src.Type != model.SourcePlex {
		if a.plugins != nil && a.plugins.SupportsDownload(src.Type) {
			return false, true, nil
		}
		return false, false, nil
	}

	now := time.Now()
	a.adminCacheMu.RLock()
	if entry, ok := a.adminCache[permissionCacheKey(src)]; ok && now.Before(entry.expiresAt) {
		a.adminCacheMu.RUnlock()
		return entry.isAdmin, entry.canDownload, nil
	}
	a.adminCacheMu.RUnlock()

	var queryErr error
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		isAdmin, canDownload, queryErr = a.emby.GetUserPolicy(ctx, src)
	case model.SourcePlex:
		isAdmin, canDownload, queryErr = a.plex.GetUserPolicy(ctx, src)
	}
	// 网络超时或服务端临时异常时不写入缓存，避免错误地将权限锁死 5 分钟
	if queryErr != nil {
		return false, false, queryErr
	}

	a.adminCacheMu.Lock()
	if a.adminCache == nil {
		a.adminCache = make(map[string]adminCacheEntry)
	}
	a.adminCache[permissionCacheKey(src)] = adminCacheEntry{
		isAdmin:     isAdmin,
		canDownload: canDownload,
		expiresAt:   time.Now().Add(sourceAdminCacheTTL),
	}
	a.adminCacheMu.Unlock()
	return isAdmin, canDownload, nil
}

// permissionCacheKey 隔离同一播放源的不同入口。
func permissionCacheKey(src model.MediaSource) string {
	return fmt.Sprintf("%s\x00%s\x00%s\x00%d", src.ID, src.ActiveLineID, src.URL, src.UpdatedAt)
}

// isSourceAdmin 判断指定播放源当前账号是否具备管理权限（带 5 分钟内存缓存）。
func (a *App) isSourceAdmin(ctx context.Context, src model.MediaSource) bool {
	isAdmin, _, _ := a.querySourcePermissions(ctx, src)
	return isAdmin
}

// checkDownloadPermission 保留网络错误，并允许只读权限查询在备用线路上重试。
func (a *App) checkDownloadPermission(ctx context.Context, src model.MediaSource) (bool, error) {
	permissions, err := a.sourcePermissionsWithDownloadFailover(ctx, src)
	return permissions.CanDownload, err
}

// sourcePermissionsWithDownloadFailover 在同一次账号查询中取得管理和下载权限。
func (a *App) sourcePermissionsWithDownloadFailover(ctx context.Context, src model.MediaSource) (model.SourcePermissions, error) {
	admin, canDownload, err := a.querySourcePermissions(ctx, src)
	if err == nil {
		return model.SourcePermissions{IsAdmin: admin, CanDownload: canDownload}, nil
	}
	var permissions model.SourcePermissions
	if a.recoverSourceLine(ctx, src, err, func(ctx context.Context, candidate model.MediaSource) error {
		var retryErr error
		permissions.IsAdmin, permissions.CanDownload, retryErr = a.querySourcePermissions(ctx, candidate)
		if retryErr == nil && !permissions.CanDownload {
			return errors.New("备用线路未授予下载权限")
		}
		return retryErr
	}) {
		return permissions, nil
	}
	return model.SourcePermissions{}, err
}

// GetSourcePermissions 供作品详情独立加载操作权限，权限检查完成后再次确认播放源可见。
func (a *App) GetSourcePermissions(sourceID string) model.SourcePermissions {
	src, err := a.store.GetSource(strings.TrimSpace(sourceID))
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return model.SourcePermissions{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	permissions, err := a.sourcePermissionsWithDownloadFailover(ctx, *src)
	current, sourceErr := a.store.GetSource(src.ID)
	if err != nil || sourceErr != nil || current == nil || !a.isSourceVisible(*current) {
		return model.SourcePermissions{}
	}
	return permissions
}

// CheckSourceAdmin 供前端查询指定播放源当前账号是否具备管理员权限。
func (a *App) CheckSourceAdmin(sourceID string) bool {
	src, err := a.store.GetSource(strings.TrimSpace(sourceID))
	if err != nil || src == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return a.isSourceAdmin(ctx, *src)
}

// RefreshRemoteTarget 触发 Emby / Jellyfin / Plex 服务端对指定媒体库、作品或单集执行普通刮削或强制刮削（需管理员权限）。
// targetKind: "library" | "item" | "episode"；force=true 表示覆盖全部元数据与图片。
func (a *App) RefreshRemoteTarget(sourceID, targetID, targetKind string, force bool) (string, error) {
	src, err := a.store.GetSource(strings.TrimSpace(sourceID))
	if err != nil || src == nil {
		return "", errors.New("未找到指定播放源")
	}
	kind := strings.ToLower(strings.TrimSpace(targetKind))
	id := strings.TrimSpace(targetID)
	if id == "" && kind != "library" {
		return "", errors.New("目标 ID 不能为空")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		recursive := kind != "episode"
		if err := a.emby.RefreshItem(ctx, *src, id, recursive, force); err != nil {
			return "", err
		}
	case model.SourcePlex:
		if kind == "library" {
			if err := a.plex.RefreshLibraryWithMode(ctx, *src, id, force); err != nil {
				return "", err
			}
		} else {
			if err := a.plex.RefreshItemWithMode(ctx, *src, id, force); err != nil {
				return "", err
			}
		}
	default:
		return "", errors.New("当前播放源不支持服务端刮削")
	}

	if kind == "item" {
		a.invalidatePlayDetailCache(src.ID, id)
	} else {
		a.invalidatePlayDetailCache(src.ID, "")
	}

	actionLabel := "刮削刷新"
	if force {
		actionLabel = "强制重新刮削"
	}
	switch kind {
	case "library":
		return fmt.Sprintf("已向服务端提交媒体库%s任务", actionLabel), nil
	case "episode":
		return fmt.Sprintf("已向服务端提交单集%s任务", actionLabel), nil
	default:
		return fmt.Sprintf("已向服务端提交作品%s任务", actionLabel), nil
	}
}

// SearchRemoteMatchCandidates 为服务端更改匹配搜索 TMDB 候选列表（优先使用本地 TMDB Key，未配置时对 Emby/Jellyfin 自动回退服务端搜索）。
func (a *App) SearchRemoteMatchCandidates(sourceID, query, mediaType string, year int) ([]model.TMDBSearchResult, error) {
	src, err := a.store.GetSource(strings.TrimSpace(sourceID))
	if err != nil || src == nil {
		return nil, errors.New("未找到指定播放源")
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []model.TMDBSearchResult{}, nil
	}

	cfg, err := a.store.GetSettings()
	if err != nil {
		return nil, err
	}
	// 1. 若已配置本地 TMDB Key，优先使用本地 TMDB 搜索引擎（中文字段更完整、支持所有服务端）
	if strings.TrimSpace(cfg.TMDBAPIKey) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return a.newScraperEngine(cfg).SearchMedia(ctx, q, mediaType, year)
	}

	// 2. 未配置本地 TMDB Key 时，Emby / Jellyfin 直接调用服务端自带 RemoteSearch
	if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return a.emby.RemoteSearch(ctx, *src, q, mediaType, year)
	}
	return nil, errors.New("请先在「设置 → 刮削与元数据」中配置 TMDB API Key，或直接输入 TMDB ID 进行匹配")
}

// RematchRemoteItem 更改 Emby / Jellyfin / Plex 服务端作品的 TMDB 匹配并触发强制刷新（需管理员权限）。
func (a *App) RematchRemoteItem(sourceID, itemID, mediaType string, tmdbID int, title string, year int) error {
	src, err := a.store.GetSource(strings.TrimSpace(sourceID))
	if err != nil || src == nil {
		return errors.New("未找到指定播放源")
	}
	id := strings.TrimSpace(itemID)
	if id == "" || tmdbID <= 0 {
		return errors.New("作品 ID 或 TMDB ID 无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		if err := a.emby.RematchItem(ctx, *src, id, mediaType, tmdbID, title, year); err != nil {
			return err
		}
	case model.SourcePlex:
		if err := a.plex.RematchItem(ctx, *src, id, tmdbID, title, year); err != nil {
			return err
		}
	default:
		return errors.New("当前播放源不支持服务端重新匹配")
	}

	a.invalidatePlayDetailCache(src.ID, id)
	return nil
}

// GetEmbyEpisodeGroupInfo 检测 Emby 服务端神医助手（StrmAssistant）剧集组外部 ID 并返回可选 TMDB 剧集组列表（仅 Emby 管理员可用）。
func (a *App) GetEmbyEpisodeGroupInfo(sourceID, itemID string) (model.EmbyEpisodeGroupInfo, error) {
	var out model.EmbyEpisodeGroupInfo
	src, err := a.store.GetSource(strings.TrimSpace(sourceID))
	if err != nil || src == nil {
		return out, errors.New("未找到指定播放源")
	}
	if src.Type != model.SourceEmby {
		return out, errors.New("仅 AniKino Server 或启用神医助手的 Emby 支持服务端剧集组设置")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	info, err := a.emby.GetEpisodeGroupInfo(ctx, *src, itemID)
	if err != nil {
		return out, err
	}
	// 原生服务已返回服务端配置的候选组，不要求客户端再次配置 TMDB。
	if info.ProviderKey == "AniKino" {
		return info, nil
	}
	info.Groups = []model.TMDBEpisodeGroup{}

	// 若本地配置了 TMDB API Key 且服务端已绑定 TMDB ID，顺带拉取可选剧集组列表供前端一键点选
	if info.TMDBID > 0 {
		if groups, gErr := a.ListTMDBEpisodeGroups(info.TMDBID); gErr == nil && len(groups) > 0 {
			info.Groups = groups
		}
	}
	return info, nil
}

// SetEmbyEpisodeGroup 通过 Emby 神医助手插件外部 ID 写入剧集组 ID 并触发强制刷新（仅 Emby 管理员可用）。
func (a *App) SetEmbyEpisodeGroup(sourceID, itemID, episodeGroupID string) error {
	src, err := a.store.GetSource(strings.TrimSpace(sourceID))
	if err != nil || src == nil {
		return errors.New("未找到指定播放源")
	}
	if src.Type != model.SourceEmby {
		return errors.New("仅 AniKino Server 或启用神医助手的 Emby 支持服务端剧集组设置")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if err := a.emby.SetEpisodeGroup(ctx, *src, itemID, episodeGroupID); err != nil {
		return err
	}
	a.invalidatePlayDetailCache(src.ID, strings.TrimSpace(itemID))
	return nil
}
