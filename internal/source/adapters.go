package source

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source/anirss"
	"github.com/wushuo894/ani-kino/internal/source/emby"
	"github.com/wushuo894/ani-kino/internal/source/plex"
	"github.com/wushuo894/ani-kino/internal/store"
)

// NewDefaultRegistry 构建包含 Emby/Jellyfin、Plex、ANI-RSS 与 Local 的默认媒体源注册表。
func NewDefaultRegistry(st *store.Store, embyCli *emby.Client, plexCli *plex.Client, aniCli *anirss.Client) *Registry {
	return NewRegistry(
		&EmbyAdapter{cli: embyCli},
		&PlexAdapter{cli: plexCli},
		&AniRSSAdapter{cli: aniCli},
		&LocalAdapter{store: st},
		&RemoteFSAdapter{store: st},
	)
}

// EmbyAdapter 统一适配 Emby 与 Jellyfin（完整实现所有可选能力接口）。
type EmbyAdapter struct {
	cli *emby.Client
}

func (a *EmbyAdapter) Types() []string { return []string{model.SourceEmby, model.SourceJellyfin} }

func (a *EmbyAdapter) TestConnection(ctx context.Context, src model.MediaSource) (model.MediaSource, error) {
	if err := a.cli.Authenticate(ctx, &src); err != nil {
		return src, err
	}
	src.Online = true
	return src, nil
}

func (a *EmbyAdapter) ListItems(ctx context.Context, src model.MediaSource) ([]model.MediaItem, error) {
	return a.cli.ListItems(ctx, src)
}

func (a *EmbyAdapter) GetPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	return a.cli.GetPlayDetail(ctx, src, itemID)
}

func (a *EmbyAdapter) ListHomeShelves(ctx context.Context, src model.MediaSource) ([]model.MediaShelf, error) {
	return a.cli.ListShelves(ctx, src, 24)
}

func (a *EmbyAdapter) ListShelfItems(ctx context.Context, src model.MediaSource, shelfID string) ([]model.MediaItem, error) {
	return a.cli.ListShelfItems(ctx, src, shelfID)
}

func (a *EmbyAdapter) SearchItems(ctx context.Context, src model.MediaSource, keyword string) ([]model.MediaItem, error) {
	return a.cli.SearchItems(ctx, src, keyword)
}

func (a *EmbyAdapter) SetFavorite(ctx context.Context, src model.MediaSource, itemID string, favorite bool) error {
	return a.cli.SetFavorite(ctx, src, itemID, favorite)
}

func (a *EmbyAdapter) ListContinueWatching(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	return a.cli.ListResume(ctx, src, limit)
}

func (a *EmbyAdapter) ListWatchHistory(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	return a.cli.ListHistory(ctx, src, limit)
}

func (a *EmbyAdapter) ClearWatchHistory(ctx context.Context, src model.MediaSource, itemID string) error {
	return a.cli.ClearWatchRecord(ctx, src, itemID)
}

func (a *EmbyAdapter) HideFromResume(ctx context.Context, src model.MediaSource, itemID, episodeID string) error {
	if src.Type != model.SourceEmby {
		return fmt.Errorf("%s 暂不支持移出继续观看", src.Type)
	}
	// Emby 原生支持 HideFromResume（同时隐藏 Resume 与 NextUp 且保留已看状态）；
	// 优先对作品 ID 调用，若剧集带有当前分集 ID 也一并隐藏，避免单集续播残留。
	err := a.cli.HideFromResume(ctx, src, itemID, true)
	epReal, _, _ := strings.Cut(strings.TrimSpace(episodeID), "::")
	itemReal, _, _ := strings.Cut(strings.TrimSpace(itemID), "::")
	if err == nil && epReal != "" && epReal != itemReal {
		_ = a.cli.HideFromResume(ctx, src, epReal, true)
	}
	return err
}

func (a *EmbyAdapter) SetPlayed(ctx context.Context, src model.MediaSource, itemID, episodeID string, played bool) error {
	target := episodeID
	if target == "" {
		target = itemID
	}
	return a.cli.SetPlayed(ctx, src, target, played)
}

func (a *EmbyAdapter) ReportProgress(ctx context.Context, src model.MediaSource, epID string, posSec, _ float64, _ bool) error {
	return a.cli.ReportPlaybackProgress(ctx, src, epID, "", posSec, false)
}

func (a *EmbyAdapter) ReportStopped(ctx context.Context, src model.MediaSource, epID string, posSec, durSec float64, completed bool) error {
	return a.cli.ReportPlaybackStopped(ctx, src, epID, "", posSec, durSec, completed)
}

func (a *EmbyAdapter) CountItems(ctx context.Context, src model.MediaSource) (int, error) {
	return a.cli.CountItems(ctx, src)
}

// PlexAdapter 适配 Plex 服务端（支持书架、搜索、观看记录与进度上报；收藏走本地存储）。
type PlexAdapter struct {
	cli *plex.Client
}

func (a *PlexAdapter) Types() []string { return []string{model.SourcePlex} }

func (a *PlexAdapter) TestConnection(ctx context.Context, src model.MediaSource) (model.MediaSource, error) {
	if err := a.cli.Authenticate(ctx, &src); err != nil {
		return src, err
	}
	src.Online = true
	return src, nil
}

func (a *PlexAdapter) ListItems(ctx context.Context, src model.MediaSource) ([]model.MediaItem, error) {
	return a.cli.ListItems(ctx, src)
}

func (a *PlexAdapter) GetPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	return a.cli.GetPlayDetail(ctx, src, itemID)
}

func (a *PlexAdapter) ListHomeShelves(ctx context.Context, src model.MediaSource) ([]model.MediaShelf, error) {
	return a.cli.ListShelves(ctx, src, 24)
}

func (a *PlexAdapter) ListShelfItems(ctx context.Context, src model.MediaSource, shelfID string) ([]model.MediaItem, error) {
	return a.cli.ListShelfItems(ctx, src, shelfID)
}

func (a *PlexAdapter) SearchItems(ctx context.Context, src model.MediaSource, keyword string) ([]model.MediaItem, error) {
	return a.cli.SearchItems(ctx, src, keyword)
}

func (a *PlexAdapter) ListContinueWatching(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	return a.cli.ListResume(ctx, src, limit)
}

func (a *PlexAdapter) ListWatchHistory(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	return a.cli.ListHistory(ctx, src, limit)
}

func (a *PlexAdapter) ClearWatchHistory(ctx context.Context, src model.MediaSource, itemID string) error {
	return a.cli.ClearWatchRecord(ctx, src, itemID)
}

func (a *PlexAdapter) HideFromResume(ctx context.Context, src model.MediaSource, itemID, _ string) error {
	return a.cli.RemoveFromContinueWatching(ctx, src, itemID)
}

func (a *PlexAdapter) SetPlayed(ctx context.Context, src model.MediaSource, itemID, episodeID string, played bool) error {
	target := episodeID
	if target == "" {
		target = itemID
	}
	return a.cli.SetPlayed(ctx, src, target, played)
}

func (a *PlexAdapter) ReportProgress(ctx context.Context, src model.MediaSource, epID string, posSec, durSec float64, completed bool) error {
	return a.cli.ReportProgress(ctx, src, epID, posSec, durSec, completed)
}

func (a *PlexAdapter) ReportStopped(ctx context.Context, src model.MediaSource, epID string, posSec, durSec float64, completed bool) error {
	return a.cli.ReportProgress(ctx, src, epID, posSec, durSec, completed)
}

func (a *PlexAdapter) CountItems(ctx context.Context, src model.MediaSource) (int, error) {
	return a.cli.CountItems(ctx, src)
}

// AniRSSAdapter 适配 ANI-RSS 订阅源（支持书架与搜索）。
type AniRSSAdapter struct {
	cli *anirss.Client
}

func (a *AniRSSAdapter) Types() []string { return []string{model.SourceAniRSS} }

func (a *AniRSSAdapter) TestConnection(ctx context.Context, src model.MediaSource) (model.MediaSource, error) {
	if err := a.cli.Authenticate(ctx, &src); err != nil {
		return src, err
	}
	src.Online = true
	return src, nil
}

func (a *AniRSSAdapter) ListItems(ctx context.Context, src model.MediaSource) ([]model.MediaItem, error) {
	return a.cli.ListItems(ctx, src)
}

func (a *AniRSSAdapter) GetPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	return a.cli.GetPlayDetail(ctx, src, itemID)
}

func (a *AniRSSAdapter) ListHomeShelves(ctx context.Context, src model.MediaSource) ([]model.MediaShelf, error) {
	return a.cli.ListShelves(ctx, src, 24)
}

func (a *AniRSSAdapter) ListShelfItems(ctx context.Context, src model.MediaSource, shelfID string) ([]model.MediaItem, error) {
	return a.cli.ListShelfItems(ctx, src, shelfID)
}

func (a *AniRSSAdapter) SearchItems(ctx context.Context, src model.MediaSource, keyword string) ([]model.MediaItem, error) {
	return a.cli.SearchItems(ctx, src, keyword)
}

func (a *AniRSSAdapter) CountItems(ctx context.Context, src model.MediaSource) (int, error) {
	return a.cli.CountItems(ctx, src)
}

// LocalAdapter 适配本地目录媒体库。
type LocalAdapter struct {
	store *store.Store
}

func (a *LocalAdapter) Types() []string { return []string{model.SourceLocal} }

func (a *LocalAdapter) TestConnection(_ context.Context, src model.MediaSource) (model.MediaSource, error) {
	if len(src.LocalPaths) == 0 {
		return src, fmt.Errorf("请至少添加一个本地媒体目录")
	}
	for _, p := range src.LocalPaths {
		info, err := os.Stat(strings.TrimSpace(p))
		if err != nil || !info.IsDir() {
			return src, fmt.Errorf("目录不存在或无法访问：%s", p)
		}
	}
	src.Online = true
	return src, nil
}

func (a *LocalAdapter) ListItems(_ context.Context, src model.MediaSource) ([]model.MediaItem, error) {
	return a.store.ListLocalItems(src.ID)
}

func (a *LocalAdapter) GetPlayDetail(_ context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	item, err := a.store.GetLocalItem(itemID)
	if err != nil {
		return nil, err
	}
	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return nil, err
	}
	hist, _ := a.store.GetWatchHistory(src.ID, itemID)
	detail := &model.PlayDetail{
		Item:     *item,
		Episodes: eps,
	}
	if hist != nil {
		detail.LastEpisodeID = hist.EpisodeID
		detail.LastPosition = hist.PositionSec
	}
	return detail, nil
}

// RemoteFSAdapter 统一适配 WebDAV / SMB / NFS 远程文件系统媒体库（共享本地 SQLite 索引与刮削体系）。
type RemoteFSAdapter struct {
	store *store.Store
}

func (a *RemoteFSAdapter) Types() []string {
	return []string{model.SourceWebDAV, model.SourceOpenList, model.SourceSMB, model.SourceNFS}
}

func (a *RemoteFSAdapter) TestConnection(ctx context.Context, src model.MediaSource) (model.MediaSource, error) {
	var (
		fsys  mediafs.FS
		close func() error
		err   error
	)
	switch src.Type {
	case model.SourceWebDAV:
		dav, cErr := mediafs.NewWebDAV(src)
		if cErr != nil {
			return src, cErr
		}
		if err = dav.TestConnection(ctx); err != nil {
			return src, err
		}
		fsys = dav
	case model.SourceOpenList:
		ol, cErr := mediafs.NewOpenListFS(src)
		if cErr != nil {
			return src, cErr
		}
		testRoot := "/"
		if len(src.LocalPaths) > 0 && strings.TrimSpace(src.LocalPaths[0]) != "" {
			testRoot = src.LocalPaths[0]
		}
		if err = ol.Test(ctx, testRoot); err != nil {
			return src, err
		}
		fsys = ol
	case model.SourceSMB:
		smbFS, cErr := mediafs.NewSMB(src)
		if cErr != nil {
			return src, cErr
		}
		close = smbFS.Close
		if err = smbFS.TestConnection(ctx); err != nil {
			_ = smbFS.Close()
			return src, err
		}
		fsys = smbFS
	case model.SourceNFS:
		nfsFS, cErr := mediafs.NewNFS(src)
		if cErr != nil {
			return src, cErr
		}
		close = nfsFS.Close
		if err = nfsFS.TestConnection(ctx); err != nil {
			_ = nfsFS.Close()
			return src, err
		}
		fsys = nfsFS
	default:
		return src, fmt.Errorf("不支持的远程文件系统类型：%s", src.Type)
	}
	if close != nil {
		defer close()
	}
	for _, dir := range src.LocalPaths {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if _, err := fsys.ReadDir(ctx, dir); err != nil {
			return src, fmt.Errorf("远程目录无法访问（%s）：%w", dir, err)
		}
	}
	src.Online = true
	return src, nil
}

func (a *RemoteFSAdapter) ListItems(_ context.Context, src model.MediaSource) ([]model.MediaItem, error) {
	items, err := a.store.ListLocalItems(src.ID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].SourceType = src.Type
	}
	return items, nil
}

func (a *RemoteFSAdapter) GetPlayDetail(_ context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	item, err := a.store.GetLocalItem(itemID)
	if err != nil {
		return nil, err
	}
	item.SourceType = src.Type
	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return nil, err
	}
	hist, _ := a.store.GetWatchHistory(src.ID, itemID)
	detail := &model.PlayDetail{
		Item:     *item,
		Episodes: eps,
	}
	if hist != nil {
		detail.LastEpisodeID = hist.EpisodeID
		detail.LastPosition = hist.PositionSec
	}
	return detail, nil
}
