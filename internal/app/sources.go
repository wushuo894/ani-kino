package app

import (
	"context"
	"errors"
	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/source/plex"
	"log"
	"strings"
	"time"
)

const (
	remoteCountSuccessTTL = 5 * time.Minute
	remoteCountFailureTTL = 60 * time.Second
)

// sourceStatsUpdatedEvent 通知前端有单个播放源的后台统计变更。
var sourceStatsUpdatedEvent = mygo.NewEvent[bool]("source-stats-updated")

// ListSources 仅读取本地数据与已完成的统计。在线校验和远端计数均按播放源后台执行。
func (a *App) ListSources() ([]model.MediaSource, error) {
	rawList, err := a.store.ListSources()
	if err != nil {
		return nil, err
	}
	list := a.filterVisibleSources(rawList)

	a.scanMu.Lock()
	for i := range list {
		if prog, ok := a.scanProgress[list[i].ID]; ok && prog.Running {
			list[i].Scanning = true
		}
	}
	a.scanMu.Unlock()

	now := time.Now()
	for i := range list {
		src := &list[i]
		if isLocalIndexedSource(src.Type) {
			continue
		}
		src.ItemCountUnknown = src.ItemCount == 0
		if src.Type == model.SourceAniRSS {
			src.Online = strings.TrimSpace(src.APIKey) != ""
		} else {
			src.Online = src.Token != "" || src.APIKey != "" || strings.TrimSpace(src.URL) != ""
		}
		if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
			src.AvatarURL = a.emby.BuildAvatarURL(*src)
		} else if src.Type == model.SourcePlex && a.plex != nil {
			src.AvatarURL = a.plex.BuildAvatarURL(*src)
		}
		if src.Type == model.SourceEmby && a.emby != nil {
			a.emby.ApplyNativeInfo(src)
		}
		a.applyRemoteSourceStats(src, now)
	}
	return list, nil
}

// applyRemoteSourceStats 只做类型判断和缓存读写，避免获取插件 VM 锁阻塞源列表。
func (a *App) applyRemoteSourceStats(src *model.MediaSource, now time.Time) {
	provider, err := a.registry.Get(src.Type)
	if err != nil {
		return
	}
	_, hasCount := provider.(source.CountProvider)
	checker, hasChecker := provider.(source.OnlineChecker)
	if !hasCount && !hasChecker {
		return
	}

	a.countMu.Lock()
	entry := a.remoteCounts[src.ID]
	if entry == nil {
		if a.remoteCounts == nil {
			a.remoteCounts = make(map[string]*remoteCountEntry)
		}
		entry = &remoteCountEntry{}
		a.remoteCounts[src.ID] = entry
	}
	if entry.onlineKnown {
		src.Online = entry.online
	}
	if entry.countKnown {
		src.ItemCount = entry.count
	}
	src.ItemCountUnknown = !entry.countKnown && src.ItemCount == 0
	shouldRefresh := (src.Online || hasChecker) && !entry.fetching && !now.Before(entry.expiresAt)
	if shouldRefresh {
		entry.fetching = true
	}
	a.countMu.Unlock()
	if shouldRefresh {
		go a.refreshRemoteSourceStats(*src, provider, checker, entry)
	}
}

// refreshRemoteSourceStats 独立请求该源的统计，失败时保留最后一次成功计数。
func (a *App) refreshRemoteSourceStats(src model.MediaSource, provider source.Provider, checker source.OnlineChecker, entry *remoteCountEntry) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 在统计任务中识别已添加的旧媒体源，首屏读取仍只访问本地缓存。
	nativeChanged := false
	if src.Type == model.SourceEmby && a.emby != nil {
		a.emby.Native(ctx, src)
		nativeChanged = a.emby.ApplyNativeInfo(&src)
	}
	online := src.Online
	var count *int
	var fetchErr error
	if stats, ok := provider.(source.StatisticsProvider); ok {
		online, count, fetchErr = stats.ReadSourceStatistics(ctx, src)
	} else {
		if checker != nil {
			online = checker.IsOnline(src)
		}
		if online {
			if counter, ok := a.registry.AsCount(src.Type); ok {
				fetched, err := counter.CountItems(ctx, src)
				fetchErr = err
				if err == nil {
					count = &fetched
				}
			}
		}
	}

	a.countMu.Lock()
	// 编辑、切线或删除会作废旧任务，迟到的结果不能覆盖新配置。
	if a.remoteCounts[src.ID] != entry {
		a.countMu.Unlock()
		return
	}
	changed := nativeChanged || (checker != nil && online != src.Online) || (count != nil && (!entry.countKnown || *count != entry.count))
	entry.fetching = false
	entry.onlineKnown, entry.online = checker != nil, online
	if count != nil {
		entry.countKnown, entry.count = true, *count
	}
	ttl := remoteCountSuccessTTL
	if fetchErr != nil || !online {
		ttl = remoteCountFailureTTL
	}
	entry.expiresAt = time.Now().Add(ttl)
	a.countMu.Unlock()

	if changed {
		a.winMu.RLock()
		w := a.mainWin
		a.winMu.RUnlock()
		if w != nil && !w.IsDestroyed() {
			sourceStatsUpdatedEvent.Emit(w, true)
		}
	}
}

// SaveSource 新增或更新播放源，返回保存后的实体；未填写名称时自动按地址或目录推导默认名称。
func (a *App) SaveSource(src model.MediaSource) (model.MediaSource, error) {
	if src.Type == "" {
		src.Type = model.SourceLocal
	}
	if src.Type == model.SourcePlex {
		src.PlexAvatarURL = plex.NormalizeAccountAvatarURL(src.PlexAvatarURL)
	}
	if err := prepareSourceLines(&src); err != nil {
		return src, err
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
	// 远端播放源（含 Emby / Jellyfin / Plex / ANI-RSS 及插件源）保存前自动完成一次认证以持久化 Token 与标识
	if !isLocalIndexedSource(src.Type) {
		if provider, pErr := a.registry.Get(src.Type); pErr == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			tested, tErr := provider.TestConnection(ctx, src)
			if tErr != nil {
				return src, tErr
			}
			src = tested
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
	a.lineFailoverMu.Lock()
	if src.ID == "" {
		src.ID = newID()
	} else if !src.Hidden {
		// 编辑播放源基础配置时，保留其原有隐藏状态（隐藏开关由 SetSourceHidden 独立维护）
		if existing, err := a.store.GetSource(src.ID); err == nil && existing != nil && existing.Hidden {
			src.Hidden = true
		}
	}
	err := a.store.SaveSource(src)
	delete(a.lineFailovers, src.ID)
	a.lineFailoverMu.Unlock()
	if err != nil {
		return src, err
	}
	a.countMu.Lock()
	delete(a.remoteCounts, src.ID)
	a.countMu.Unlock()
	a.invalidatePlayDetailCache(src.ID, "")
	a.invalidateStreams(src.ID)
	a.invalidateSourceAdminCache(src.ID)
	saved, err := a.store.GetSource(src.ID)
	if err != nil {
		return src, err
	}
	if checker, ok := a.registry.AsOnlineChecker(saved.Type); ok {
		saved.Online = checker.IsOnline(*saved)
	} else if saved.Type == model.SourceEmby || saved.Type == model.SourceJellyfin || saved.Type == model.SourcePlex {
		saved.Online = saved.Token != "" || saved.APIKey != ""
	} else if saved.Type == model.SourceAniRSS {
		saved.Online = strings.TrimSpace(saved.APIKey) != ""
	} else if saved.Type == model.SourceOpenList {
		saved.Online = strings.TrimSpace(saved.URL) != "" && strings.TrimSpace(saved.APIKey) != ""
	} else if isRemoteFSSource(saved.Type) {
		saved.Online = strings.TrimSpace(saved.URL) != ""
	} else if !isLocalIndexedSource(saved.Type) {
		saved.Online = saved.Token != "" || saved.APIKey != "" || strings.TrimSpace(saved.URL) != ""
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
	if err := prepareSourceLines(&src); err != nil {
		return nil, err
	}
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

// TestSourceConnection 通过统一媒体源注册表测试播放源连通性与认证凭据。
func (a *App) TestSourceConnection(src model.MediaSource) (result model.MediaSource, testErr error) {
	started := time.Now()
	stage := "config"
	// 记录用户主动发起的测试，使用错误类别避免输出源地址或认证信息。
	defer func() {
		log.Printf("[AniKino][Source] connection_test source=%q type=%q stage=%s elapsedMs=%d error=%s",
			src.ID, src.Type, stage, time.Since(started).Milliseconds(), netproxy.DiagnosticError(testErr))
	}()
	if err := prepareSourceLines(&src); err != nil {
		return src, err
	}
	stage = "provider"
	provider, err := a.registry.Get(src.Type)
	if err != nil {
		return src, err
	}
	stage = "connect"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return provider.TestConnection(ctx, src)
}

// DeleteSource 删除播放源；若该源被设为默认首页则自动回退到全部播放源。
func (a *App) DeleteSource(sourceID string) error {
	a.lineFailoverMu.Lock()
	var deletedType string
	if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
		deletedType = src.Type
	}
	err := a.store.DeleteSource(sourceID)
	delete(a.lineFailovers, sourceID)
	a.lineFailoverMu.Unlock()
	if err != nil {
		return err
	}
	a.countMu.Lock()
	delete(a.remoteCounts, sourceID)
	a.countMu.Unlock()
	a.invalidatePlayDetailCache(sourceID, "")
	a.invalidateStreams(sourceID)
	a.invalidateSourceAdminCache(sourceID)
	if cfg, err := a.store.GetSettings(); err == nil && cfg.DefaultHomeSourceID == sourceID {
		cfg.DefaultHomeSourceID = ""
		_ = a.store.SaveSettings(cfg)
	}
	if deletedType != model.SourceLocal {
		a.scheduleAutoWebDAVPush("delete-source")
	}
	return nil
}

// ReorderSources 按前端拖拽或微调后的顺序持久化播放源排序权重。
func (a *App) ReorderSources(sourceIDs []string) error {
	if len(sourceIDs) == 0 {
		return nil
	}
	a.lineFailoverMu.Lock()
	err := a.store.ReorderSources(sourceIDs)
	a.lineFailoverMu.Unlock()
	if err != nil {
		return err
	}
	a.scheduleAutoWebDAVPush("reorder-sources")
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
