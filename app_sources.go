package main

import (
	"context"
	"errors"
	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"strings"
	"time"
)

// ListSources 返回全部播放源并附加当前扫描状态。
func (a *App) ListSources() ([]model.MediaSource, error) {
	list, err := a.store.ListSources()
	if err != nil {
		return nil, err
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	for i := range list {
		if prog, ok := a.scanProgress[list[i].ID]; ok && prog.Running {
			list[i].Scanning = true
		}
		if list[i].Type == model.SourceEmby || list[i].Type == model.SourceJellyfin || list[i].Type == model.SourcePlex || list[i].Type == model.SourceAniRSS {
			if list[i].Type == model.SourceAniRSS {
				list[i].Online = strings.TrimSpace(list[i].APIKey) != ""
			} else {
				list[i].Online = list[i].Token != "" || list[i].APIKey != ""
			}
			if list[i].Type == model.SourceEmby || list[i].Type == model.SourceJellyfin {
				list[i].AvatarURL = a.emby.BuildAvatarURL(list[i])
			}
			a.countMu.RLock()
			cnt, ok := a.remoteCounts[list[i].ID]
			a.countMu.RUnlock()
			if !ok && list[i].Online {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				var fetched int
				var fetchErr error
				switch list[i].Type {
				case model.SourcePlex:
					fetched, fetchErr = a.plex.CountItems(ctx, list[i])
				case model.SourceAniRSS:
					fetched, fetchErr = a.anirss.CountItems(ctx, list[i])
				default:
					fetched, fetchErr = a.emby.CountItems(ctx, list[i])
				}
				if fetchErr == nil {
					cnt = fetched
					a.countMu.Lock()
					a.remoteCounts[list[i].ID] = fetched
					a.countMu.Unlock()
				}
				cancel()
			}
			list[i].ItemCount = cnt
		}
	}
	return list, nil
}

// SaveSource 新增或更新播放源，返回保存后的实体；未填写名称时自动按地址或目录推导默认名称。
func (a *App) SaveSource(src model.MediaSource) (model.MediaSource, error) {
	if src.Type == "" {
		src.Type = model.SourceLocal
	}
	if src.Type == model.SourceLocal && len(src.LocalPaths) == 0 {
		return src, errors.New("请至少选择一个本地刮削目录")
	}
	if src.Type != model.SourceLocal && strings.TrimSpace(src.URL) == "" {
		return src, errors.New("请填写播放源服务器地址")
	}
	src.Name = strings.TrimSpace(src.Name)
	if src.Name == "" {
		src.Name = deriveDefaultSourceName(src)
	}
	// Emby / Jellyfin / Plex 保存前自动完成一次认证以持久化 Token 与标识
	if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.emby.Authenticate(ctx, &src); err != nil {
			return src, err
		}
	} else if src.Type == model.SourcePlex {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.plex.Authenticate(ctx, &src); err != nil {
			return src, err
		}
	} else if src.Type == model.SourceAniRSS {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.anirss.Authenticate(ctx, &src); err != nil {
			return src, err
		}
	}
	if isLocalIndexedSource(src.Type) {
		if src.Type == model.SourceOpenList {
			src.Username = ""
			if strings.TrimSpace(src.APIKey) == "" {
				return src, errors.New("请填写 OpenList Token")
			}
		} else if src.Type != model.SourceLocal && len(src.LocalPaths) == 0 {
			src.LocalPaths = []string{"/"}
		}
		src.ScrapeLanguage = strings.TrimSpace(src.ScrapeLanguage)
		if src.ScrapeThreads < 0 {
			src.ScrapeThreads = 0
		} else if src.ScrapeThreads > 16 {
			src.ScrapeThreads = 16
		}
		if src.ScrapeDelayMs < 0 {
			src.ScrapeDelayMs = 0
		} else if src.ScrapeDelayMs > 30000 {
			src.ScrapeDelayMs = 30000
		}
		if src.ScrapeMaxBackdrops < 0 {
			src.ScrapeMaxBackdrops = 0
		} else if src.ScrapeMaxBackdrops > 10 {
			src.ScrapeMaxBackdrops = 10
		}
		if src.Type != model.SourceLocal {
			src.ScrapeWriteNFO = false
			src.ScrapeDownloadImages = false
		}
	}
	if src.ID == "" {
		src.ID = newID()
	}
	if err := a.store.SaveSource(src); err != nil {
		return src, err
	}
	saved, err := a.store.GetSource(src.ID)
	if err != nil {
		return src, err
	}
	if saved.Type == model.SourceEmby || saved.Type == model.SourceJellyfin || saved.Type == model.SourcePlex {
		saved.Online = saved.Token != "" || saved.APIKey != ""
	} else if saved.Type == model.SourceAniRSS {
		saved.Online = strings.TrimSpace(saved.APIKey) != ""
	} else if saved.Type == model.SourceOpenList {
		saved.Online = strings.TrimSpace(saved.URL) != "" && strings.TrimSpace(saved.APIKey) != ""
	} else if isRemoteFSSource(saved.Type) {
		saved.Online = strings.TrimSpace(saved.URL) != ""
	}
	if saved.Type != model.SourceLocal {
		a.scheduleAutoWebDAVPush("save-source")
	}
	return *saved, nil
}

// isLocalIndexedSource 判断播放源是否采用本地 SQLite 索引与刮削流水线（本地目录 / WebDAV / SMB / NFS）。
func isLocalIndexedSource(srcType string) bool {
	return srcType == model.SourceLocal || isRemoteFSSource(srcType)
}

// isRemoteFSSource 判断播放源是否为远程文件系统（WebDAV / OpenList / SMB / NFS），用于启用防网盘风控策略。
func isRemoteFSSource(srcType string) bool {
	return srcType == model.SourceWebDAV || srcType == model.SourceOpenList || srcType == model.SourceSMB || srcType == model.SourceNFS
}

// BrowseRemoteDirs 统一浏览 WebDAV / OpenList / SMB / NFS 在指定远程路径下的子目录列表（供前端远程目录浏览器使用）。
func (a *App) BrowseRemoteDirs(src model.MediaSource, dirPath string) ([]model.RemoteDirEntry, error) {
	if strings.TrimSpace(src.URL) == "" {
		return nil, errors.New("请先填写服务器地址")
	}
	// 新建尚未保存的播放源 ID 为空，补临时占位 ID 以便 FormatRemotePath / ParseRemotePath 正确剥离协议前缀
	if strings.TrimSpace(src.ID) == "" {
		src.ID = "preview"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	target := mediafs.CleanRemoteRelPath(dirPath)

	var (
		entries []mediafs.Entry
		err     error
	)
	switch src.Type {
	case model.SourceWebDAV:
		dav, cErr := mediafs.NewWebDAV(src)
		if cErr != nil {
			return nil, cErr
		}
		entries, err = dav.ListSubDirs(ctx, target)
	case model.SourceOpenList:
		ol, cErr := mediafs.NewOpenListFS(src)
		if cErr != nil {
			return nil, cErr
		}
		entries, err = ol.ListSubDirs(ctx, target)
	case model.SourceSMB:
		smbFS, cErr := mediafs.NewSMB(src)
		if cErr != nil {
			return nil, cErr
		}
		defer smbFS.Close()
		entries, err = smbFS.ListSubDirs(ctx, target)
	case model.SourceNFS:
		nfsFS, cErr := mediafs.NewNFS(src)
		if cErr != nil {
			return nil, cErr
		}
		defer nfsFS.Close()
		entries, err = nfsFS.ListSubDirs(ctx, target)
	default:
		return nil, errors.New("当前播放源类型不支持远程目录浏览")
	}
	if err != nil {
		return nil, err
	}
	out := make([]model.RemoteDirEntry, 0, len(entries))
	for _, e := range entries {
		rel := e.Path
		if _, _, parsedRel, ok := mediafs.ParseRemotePath(e.Path); ok {
			rel = parsedRel
		}
		out = append(out, model.RemoteDirEntry{
			Name: e.Name,
			Path: mediafs.CleanRemoteRelPath(rel),
		})
	}
	return out, nil
}

// BrowseWebDAVDirs 兼容旧调用，委托给 BrowseRemoteDirs。
func (a *App) BrowseWebDAVDirs(src model.MediaSource, dirPath string) ([]model.RemoteDirEntry, error) {
	src.Type = model.SourceWebDAV
	return a.BrowseRemoteDirs(src, dirPath)
}

// TestSourceConnection 通过统一媒体源注册表测试播放源连通性与认证凭据。
func (a *App) TestSourceConnection(src model.MediaSource) (model.MediaSource, error) {
	provider, err := a.registry.Get(src.Type)
	if err != nil {
		return src, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return provider.TestConnection(ctx, src)
}

// DeleteSource 删除播放源；若该源被设为默认首页则自动回退到全部播放源。
func (a *App) DeleteSource(sourceID string) error {
	var deletedType string
	if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
		deletedType = src.Type
	}
	if err := a.store.DeleteSource(sourceID); err != nil {
		return err
	}
	if cfg, err := a.store.GetSettings(); err == nil && cfg.DefaultHomeSourceID == sourceID {
		cfg.DefaultHomeSourceID = ""
		_ = a.store.SaveSettings(cfg)
	}
	if deletedType != model.SourceLocal {
		a.scheduleAutoWebDAVPush("delete-source")
	}
	return nil
}

// PickLocalDirectory 打开系统目录选择器。
func (a *App) PickLocalDirectory() (string, error) {
	entries, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:                      "选择本地刮削媒体目录",
		Directory:                  true,
		TreatPackagesAsDirectories: true,
	})
	if err != nil || len(entries) == 0 {
		return "", err
	}
	return entries[0], nil
}
