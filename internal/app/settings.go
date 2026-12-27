package app

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/source/local"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// GetSettings 获取全局应用与播放器设置。
func (a *App) GetSettings() (model.AppSettings, error) {
	return a.store.GetSettings()
}

func collectEnabledDanmakuSources(cfg model.AppSettings) []model.DanmakuAPISource {
	out := make([]model.DanmakuAPISource, 0, len(cfg.DanmakuAPISources))
	for _, s := range cfg.DanmakuAPISources {
		if s.Enabled && strings.TrimSpace(s.URL) != "" {
			out = append(out, s)
		}
	}
	return out
}

// SaveSettings 保存全局应用与播放器设置。
func (a *App) SaveSettings(cfg model.AppSettings) error {
	if err := a.store.SaveSettings(cfg); err != nil {
		return err
	}
	netproxy.Configure(cfg)
	if a.stream != nil {
		a.stream.SetMaxCacheMB(cfg.ImageCacheMaxMB)
		a.stream.EnforceCacheLimitAsync()
	}
	a.syncTray(cfg.EnableTray)
	a.syncDownloaderConfig(cfg)
	// 若当前正在播放且已加载弹幕，递增版本号让前端 Canvas 即时热更新弹幕区域/字号/透明度/速度/屏蔽规则
	a.dmMu.Lock()
	if len(a.curDmComments) > 0 {
		a.curDmVersion++
	}
	a.dmMu.Unlock()
	a.scheduleAutoWebDAVPush("save-settings")
	return nil
}

// TestProxy 测试指定代理地址连通性并返回响应延迟（毫秒）。
func (a *App) TestProxy(proxyURL string) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return netproxy.TestConnectivity(ctx, proxyURL)
}

// resolvePlayTargetAndProxy 根据多线程预读与代理配置，决定直连透传 http-proxy 给 libmpv 还是经本地代理转发（支持 SOCKS5）。
func (a *App) resolvePlayTargetAndProxy(target string, cfg model.AppSettings, src model.MediaSource) (string, string) {
	isHTTP := strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")
	if !isHTTP {
		return target, ""
	}
	// WebDAV / SMB / NFS 经由本机回环 /stream/video 单路透传，禁止再套多线程分片并发连接，避免触发网盘风控
	if isRemoteFSSource(src.Type) {
		return target, ""
	}
	if cfg.MultiThreadStream {
		return a.stream.RegisterRangeProxy(target, cfg.MultiThreadConns, src), ""
	}
	proxyURL, isSocks := netproxy.ResolveForStream(target, src.ProxyURL)
	if proxyURL == "" {
		return target, ""
	}
	if isSocks {
		// libmpv 原生 http-proxy 不支持 SOCKS5，经由内置 Go 本地代理单路透传
		return a.stream.RegisterRangeProxy(target, 1, src), ""
	}
	return target, proxyURL
}

// OpenLogDirectory 打开日志目录。
func (a *App) OpenLogDirectory() error {
	if err := os.MkdirAll(a.paths.LogDir, 0o700); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(a.paths.LogDir)
}

// OpenDataDirectory 打开配置与数据库所在目录。
func (a *App) OpenDataDirectory() error {
	return mygo.Shell.OpenPath(a.paths.ConfigDir)
}

// GetImageCacheStats 返回远端图片本地磁盘缓存占用统计。
func (a *App) GetImageCacheStats() model.ImageCacheStats {
	count, total := a.stream.CacheStats()
	return model.ImageCacheStats{FileCount: count, TotalSize: total}
}

// ClearImageCache 清空本地图片缓存。
func (a *App) ClearImageCache() error {
	return a.stream.ClearCache()
}

// CopyText 写入系统剪贴板。
func (a *App) CopyText(text string) {
	mygo.Clipboard.WriteText(text)
}

// GetUpdateStatus 返回当前应用更新状态快照（供自定义 Vue 更新弹窗实时轮询）。
func (a *App) GetUpdateStatus() model.AppUpdateStatus {
	a.updMu.Lock()
	st := a.updStatus
	a.updMu.Unlock()
	if st.State == "" {
		st.State = "idle"
	}
	st.CurrentVersion = a.GetAppVersion()
	st.BuiltinEnabled = mygo.Updater.Enabled()
	return st
}

// CheckForUpdates 使用 mygo.Updater 检查新版本；若当前为未签名开发构建，自动回退查询 GitHub Releases。
func (a *App) CheckForUpdates() model.AppUpdateStatus {
	curVer := a.GetAppVersion()
	builtin := mygo.Updater.Enabled()

	a.updMu.Lock()
	a.updStatus = model.AppUpdateStatus{
		State:          "checking",
		BuiltinEnabled: builtin,
		CurrentVersion: curVer,
		ReleaseURL:     "https://github.com/wushuo894/ani-kino/releases/latest",
	}
	a.pendingUpd = nil
	a.updMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if builtin {
		up, err := mygo.Updater.Check(ctx)
		a.updMu.Lock()
		defer a.updMu.Unlock()
		if err != nil {
			a.updStatus.State = "error"
			a.updStatus.Error = fmt.Sprintf("检查更新失败：%v", err)
			return a.updStatus
		}
		if up == nil {
			a.updStatus.State = "uptodate"
			a.updStatus.LatestVersion = curVer
			return a.updStatus
		}
		a.pendingUpd = up
		a.updStatus.State = "available"
		a.updStatus.LatestVersion = strings.TrimPrefix(up.Version, "v")
		a.updStatus.ReleaseNotes = strings.TrimSpace(up.Notes)
		if !up.Date.IsZero() {
			a.updStatus.PublishedAt = up.Date.Format("2006-01-02")
		}
		return a.updStatus
	}

	// 开发版 / 未启用签名更新的构建：回退探测 GitHub Releases API，仍可在自定义弹窗中查看版本动态
	latest, notes, pubDate, htmlURL, err := fetchLatestGitHubRelease(ctx)
	a.updMu.Lock()
	defer a.updMu.Unlock()
	if err != nil {
		a.updStatus.State = "error"
		a.updStatus.Error = err.Error()
		return a.updStatus
	}
	if htmlURL != "" {
		a.updStatus.ReleaseURL = htmlURL
	}
	a.updStatus.LatestVersion = latest
	a.updStatus.ReleaseNotes = notes
	a.updStatus.PublishedAt = pubDate
	if latest != "" && compareSemver(latest, curVer) > 0 {
		a.updStatus.State = "available"
	} else {
		a.updStatus.State = "uptodate"
	}
	return a.updStatus
}

// InstallAppUpdate 异步下载并安装 mygo.Updater 发现的新版本，实时更新下载进度。
func (a *App) InstallAppUpdate() error {
	a.updMu.Lock()
	up := a.pendingUpd
	if up == nil {
		a.updMu.Unlock()
		return errors.New("当前构建不支持应用内一键安装，请点击前往 GitHub 下载安装包")
	}
	if a.updStatus.State == "downloading" {
		a.updMu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelUpdDL = cancel
	a.updStatus.State = "downloading"
	a.updStatus.Downloaded = 0
	a.updStatus.Total = 0
	a.updStatus.ProgressPct = 0
	a.updStatus.Error = ""
	a.updMu.Unlock()

	go func() {
		defer cancel()
		err := up.Install(ctx, func(downloaded, total int64) {
			pct := 0
			if total > 0 {
				pct = int(downloaded * 100 / total)
				if pct > 100 {
					pct = 100
				}
			}
			a.updMu.Lock()
			a.updStatus.Downloaded = downloaded
			a.updStatus.Total = total
			a.updStatus.ProgressPct = pct
			a.updMu.Unlock()
		})
		a.updMu.Lock()
		a.cancelUpdDL = nil
		if err != nil {
			if errors.Is(err, context.Canceled) {
				a.updStatus.State = "available"
				a.updStatus.Error = ""
			} else {
				a.updStatus.State = "error"
				a.updStatus.Error = fmt.Sprintf("下载或安装更新失败：%v", err)
			}
		} else {
			a.updStatus.State = "ready"
			a.updStatus.ProgressPct = 100
		}
		a.updMu.Unlock()
	}()
	return nil
}

// CancelAppUpdate 取消正在进行的应用更新下载。
func (a *App) CancelAppUpdate() {
	a.updMu.Lock()
	cancel := a.cancelUpdDL
	a.updMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// RelaunchApp 安装更新完成后立即重启应用。
func (a *App) RelaunchApp() {
	a.Shutdown()
	mygo.App.Relaunch()
}

func fetchLatestGitHubRelease(ctx context.Context) (version, notes, pubDate, htmlURL string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/wushuo894/ani-kino/releases/latest", nil)
	if err != nil {
		return "", "", "", "", err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("Accept", "application/vnd.github+json")
	cli := &http.Client{Timeout: 10 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return "", "", "", "", fmt.Errorf("无法连接 GitHub Releases：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", "", "", "https://github.com/wushuo894/ani-kino/releases", nil
	}
	if resp.StatusCode >= 400 {
		return "", "", "", "", fmt.Errorf("查询发行版本失败（HTTP %d）", resp.StatusCode)
	}
	var rel struct {
		TagName     string `json:"tag_name"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
		HTMLURL     string `json:"html_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", "", "", "", err
	}
	ver := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	dateStr := ""
	if len(rel.PublishedAt) >= 10 {
		dateStr = rel.PublishedAt[:10]
	}
	return ver, strings.TrimSpace(rel.Body), dateStr, rel.HTMLURL, nil
}

func compareSemver(a, b string) int {
	clean := func(s string) [3]int {
		s = strings.TrimPrefix(strings.TrimSpace(s), "v")
		if idx := strings.IndexByte(s, '-'); idx >= 0 {
			s = s[:idx]
		}
		parts := strings.Split(s, ".")
		var out [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			var n int
			_, _ = fmt.Sscanf(parts[i], "%d", &n)
			out[i] = n
		}
		return out
	}
	va, vb := clean(a), clean(b)
	for i := 0; i < 3; i++ {
		if va[i] > vb[i] {
			return 1
		}
		if va[i] < vb[i] {
			return -1
		}
	}
	return 0
}

// ExportConfigBackup 将播放源配置、全局设置与本地收藏一键导出为 JSON 备份文件。
func (a *App) ExportConfigBackup() (string, error) {
	defaultName := fmt.Sprintf("anikino-backup-%s.json", time.Now().Format("20060102"))
	savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出 AniKino 配置备份",
		DefaultPath: defaultName,
		Filters:     []mygo.FileFilter{{Name: "JSON 备份文件", Extensions: []string{"json"}}},
	})
	if err != nil || strings.TrimSpace(savePath) == "" {
		return "", err
	}
	sources, err := a.store.ListSources()
	if err != nil {
		return "", err
	}
	cfg, err := a.GetSettings()
	if err != nil {
		return "", err
	}
	favs, err := a.store.ListFavorites()
	if err != nil {
		return "", err
	}
	backup := model.ConfigBackup{
		SchemaVersion: 1,
		AppVersion:    a.GetAppVersion(),
		ExportedAt:    time.Now().UnixMilli(),
		Sources:       sources,
		Settings:      cfg,
		Favorites:     favs,
	}
	raw, err := json.MarshalIndent(backup, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(savePath, raw, 0o600); err != nil {
		return "", err
	}
	log.Printf("[AniKino] 已导出配置备份至 %s（%d 个播放源，%d 条收藏）", savePath, len(sources), len(favs))
	return savePath, nil
}

// ImportConfigBackup 从 JSON 备份文件恢复播放源、全局设置与本地收藏。
func (a *App) ImportConfigBackup() (model.ImportResult, error) {
	picked, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择 AniKino 配置备份文件（.json）",
		Directory: false,
	})
	if err != nil || len(picked) == 0 {
		return model.ImportResult{}, err
	}
	raw, err := os.ReadFile(picked[0])
	if err != nil {
		return model.ImportResult{}, fmt.Errorf("读取备份文件失败：%w", err)
	}
	var backup model.ConfigBackup
	if err := json.Unmarshal(raw, &backup); err != nil {
		return model.ImportResult{}, fmt.Errorf("备份文件格式无效：%w", err)
	}
	if backup.SchemaVersion <= 0 {
		return model.ImportResult{}, errors.New("不是有效的 AniKino 配置备份文件")
	}
	return a.restoreBackup(backup)
}

// restoreBackup 统计实际写入结果，空白或损坏的记录不计为成功。
func (a *App) restoreBackup(backup model.ConfigBackup) (model.ImportResult, error) {
	importedSources := 0
	failedSources := 0
	var firstErr error
	for _, src := range backup.Sources {
		if strings.TrimSpace(src.Name) == "" {
			failedSources++
			continue
		}
		if src.ID == "" {
			src.ID = newID()
		}
		if err := a.store.SaveSource(src); err != nil {
			failedSources++
			if firstErr == nil {
				firstErr = fmt.Errorf("恢复播放源 %q 失败：%w", src.Name, err)
			}
			log.Printf("[AniKino] 导入播放源 %q 失败：%v", src.Name, err)
			continue
		}
		importedSources++
	}
	settingsFailed := false
	if backup.Settings.Theme != "" {
		if err := a.store.SaveSettings(backup.Settings); err != nil {
			settingsFailed = true
			if firstErr == nil {
				firstErr = fmt.Errorf("恢复全局设置失败：%w", err)
			}
			log.Printf("[AniKino] 导入全局设置失败：%v", err)
		}
	}
	importedFavs := 0
	failedFavs := 0
	for _, fav := range backup.Favorites {
		if strings.TrimSpace(fav.SourceID) == "" || strings.TrimSpace(fav.ItemID) == "" {
			failedFavs++
			continue
		}
		if err := a.store.UpsertFavorite(fav.SourceID, fav.ItemID, fav.CreatedAt); err != nil {
			failedFavs++
			if firstErr == nil {
				firstErr = fmt.Errorf("恢复收藏失败：%w", err)
			}
			log.Printf("[AniKino] 导入收藏 %s/%s 失败：%v", fav.SourceID, fav.ItemID, err)
			continue
		}
		importedFavs++
	}
	settingsSaved := backup.Settings.Theme != "" && !settingsFailed
	if importedSources == 0 && importedFavs == 0 && !settingsSaved {
		if firstErr == nil {
			firstErr = errors.New("备份中没有可恢复的有效记录或全局设置")
		}
		return model.ImportResult{}, firstErr
	}
	// 只有真正写入的设置才能显示为已恢复。
	summary := fmt.Sprintf("已恢复 %d 个播放源、%d 条收藏", importedSources, importedFavs)
	if settingsSaved {
		summary += "与全局设置"
	}
	var warnings []string
	if failedSources > 0 {
		warnings = append(warnings, fmt.Sprintf("%d 个播放源无效或写入失败", failedSources))
	}
	if failedFavs > 0 {
		warnings = append(warnings, fmt.Sprintf("%d 条收藏无效或写入失败", failedFavs))
	}
	if settingsFailed {
		warnings = append(warnings, "全局设置写入失败")
	} else if !settingsSaved {
		warnings = append(warnings, "缺少有效的全局设置，保留原设置")
	}
	if len(warnings) > 0 {
		summary += "；" + strings.Join(warnings, "、")
	}
	log.Printf("[AniKino] 配置导入完成：%s", summary)
	return model.ImportResult{Summary: summary, Partial: len(warnings) > 0}, nil
}

// ExportDiagnosticsZip 打包运行环境信息、脱敏设置摘要与应用日志为诊断 zip 包。
func (a *App) ExportDiagnosticsZip() (string, error) {
	defaultName := fmt.Sprintf("anikino-diagnostics-%s.zip", time.Now().Format("20060102-150405"))
	savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出 AniKino 诊断包",
		DefaultPath: defaultName,
		Filters:     []mygo.FileFilter{{Name: "ZIP 诊断包", Extensions: []string{"zip"}}},
	})
	if err != nil || strings.TrimSpace(savePath) == "" {
		return "", err
	}
	f, err := os.Create(savePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	defer zw.Close()

	writeJSONEntry := func(name string, payload any) {
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return
		}
		if w, err := zw.Create(name); err == nil {
			_, _ = w.Write(raw)
		}
	}

	cfg, _ := a.GetSettings()
	st := a.GetPlayerStatus()
	sources, _ := a.store.ListSources()
	// 脱敏处理：移除密码、Token、API Key 与弹幕密钥
	redactedSources := make([]map[string]any, 0, len(sources))
	for _, s := range sources {
		redactedSources = append(redactedSources, map[string]any{
			"id":            s.ID,
			"name":          s.Name,
			"type":          s.Type,
			"url":           s.URL,
			"skipTlsVerify": s.SkipTLSVerify,
			"hasProxy":      s.ProxyURL != "",
			"hasAuth":       s.Token != "" || s.APIKey != "" || s.Password != "",
			"localPathCnt":  len(s.LocalPaths),
		})
	}
	redactedCfg := cfg
	for i := range redactedCfg.DanmakuAPISources {
		redactedCfg.DanmakuAPISources[i].APIKey = ""
	}

	writeJSONEntry("system-info.json", map[string]any{
		"appVersion":    a.GetAppVersion(),
		"goVersion":     runtime.Version(),
		"os":            runtime.GOOS,
		"arch":          runtime.GOARCH,
		"exportedAt":    time.Now().Format(time.RFC3339),
		"playerStatus":  st,
		"sourceSummary": redactedSources,
	})
	writeJSONEntry("settings-redacted.json", redactedCfg)

	if entries, err := os.ReadDir(a.paths.LogDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			full := filepath.Join(a.paths.LogDir, e.Name())
			srcFile, err := os.Open(full)
			if err != nil {
				continue
			}
			if w, err := zw.Create("logs/" + e.Name()); err == nil {
				_, _ = io.Copy(w, srcFile)
			}
			_ = srcFile.Close()
		}
	}
	log.Printf("[AniKino] 已导出诊断包：%s", savePath)
	return savePath, nil
}

// WindowMinimize 最小化主窗口（供 Windows 沉浸式胶囊控制按钮调用）。
func (a *App) WindowMinimize() {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		w.Minimize()
	}
}

// WindowToggleMaximize 切换主窗口最大化/还原状态，返回切换后是否处于最大化。
func (a *App) WindowToggleMaximize() bool {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w == nil || w.IsDestroyed() {
		return false
	}
	if w.IsMaximized() {
		w.Unmaximize()
		return false
	}
	w.Maximize()
	return true
}

// WindowClose 关闭主窗口。
func (a *App) WindowClose() {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		w.Close()
	}
}

// GetAppVersion 返回当前应用版本号。
func (a *App) GetAppVersion() string {
	v := strings.TrimPrefix(mygo.App.Version(), "v")
	if v == "" {
		return "0.1.0-dev"
	}
	return v
}

// GetStreamBaseURL 返回当前本地回环流媒体与图片缓存服务根地址，供前端持久化缓存重映射图片端口。
func (a *App) GetStreamBaseURL() string {
	if a.stream == nil {
		return ""
	}
	return a.stream.BaseURL()
}

// ---- anikino:// 自定义 URL Scheme 唤起与直链播放 ----

// ParseDeepLink 解析 anikino:// 协议链接：
//   - anikino://play?url=<视频直链或本地路径>&title=<标题>&sub=<外挂字幕>&pos=<起始秒数>&preset=<画质预设>
//   - anikino://open?source=<sourceId或anirss>&item=<itemId>&season=<季>&episode=<集>&pos=<秒>&autoplay=1
//   - anikino://open?tmdbId=<id>&type=<movie|series>&season=<季>&episode=<集>&pos=<秒>
//   - anikino://open?bangumiId=<id>&season=<季>&episode=<集>&pos=<秒>
//   - anikino://search?q=<关键词>
//   - anikino://go/<home|library|favorites|history|sources|settings|plugins|downloads>
//   - anikino://plugin/install?id=<插件ID> 或 ?url=<https://...akpkg>
//   - anikino://source/add?type=<源类型>&name=<名称>&url=<地址>&username=<用户名>（忽略凭据参数）
//   - anikino://control/<toggle|play|pause|next|prev|seek|mute|volume|stop>
func ParseDeepLink(rawURL string) (*model.DeepLinkAction, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("无效的协议链接：%w", err)
	}
	if !strings.EqualFold(u.Scheme, "anikino") {
		return nil, fmt.Errorf("不支持的协议：%s", u.Scheme)
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	subPath := strings.ToLower(strings.Trim(u.Path, "/"))
	if host == "" && subPath != "" {
		parts := strings.SplitN(subPath, "/", 2)
		host = parts[0]
		if len(parts) > 1 {
			subPath = parts[1]
		} else {
			subPath = ""
		}
	}

	q := u.Query()
	firstNonEmpty := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(q.Get(k)); v != "" {
				return v
			}
		}
		return ""
	}

	act := &model.DeepLinkAction{
		RawURL: rawURL,
		Action: host,
		URL:    strings.TrimSpace(q.Get("url")),
		Title:  strings.TrimSpace(q.Get("title")),
		SubURL: strings.TrimSpace(q.Get("sub")),
		Preset: strings.TrimSpace(q.Get("preset")),
		Source: strings.TrimSpace(q.Get("source")),
		ItemID: strings.TrimSpace(q.Get("item")),
	}
	if posStr := firstNonEmpty("pos", "t", "time"); posStr != "" {
		if v, pErr := strconv.ParseFloat(posStr, 64); pErr == nil && v > 0 {
			act.StartSec = v
		}
	}
	if sStr := firstNonEmpty("season", "s"); sStr != "" {
		if v, pErr := strconv.Atoi(sStr); pErr == nil && v >= 0 {
			act.Season = v
		}
	}
	if epStr := firstNonEmpty("episode", "ep", "e"); epStr != "" {
		if v, pErr := strconv.ParseFloat(epStr, 64); pErr == nil && v > 0 {
			act.Episode = v
		}
	}
	if tmdbStr := firstNonEmpty("tmdbId", "tmdbid", "tmdb"); tmdbStr != "" {
		if v, pErr := strconv.Atoi(tmdbStr); pErr == nil && v > 0 {
			act.TMDBID = v
		}
	}
	if bgmStr := firstNonEmpty("bangumiId", "bangumiid", "bgmId", "bgmid", "bgm"); bgmStr != "" {
		if v, pErr := strconv.Atoi(bgmStr); pErr == nil && v > 0 {
			act.BangumiID = v
		}
	}
	if mt := strings.ToLower(firstNonEmpty("type", "mediaType", "mediatype")); mt != "" {
		switch mt {
		case "movie", "film":
			act.MediaType = model.MediaMovie
		case "series", "tv", "show", "anime":
			act.MediaType = model.MediaSeries
		}
	}
	auto := strings.ToLower(strings.TrimSpace(q.Get("autoplay")))
	act.Autoplay = auto == "1" || auto == "true" || auto == "yes"

	switch host {
	case "play":
		if act.URL == "" {
			return nil, errors.New("anikino://play 缺少 url 参数")
		}
	case "open":
		if act.ItemID == "" && act.Source == "" && act.TMDBID == 0 && act.BangumiID == 0 {
			return nil, errors.New("anikino://open 缺少 source、item、tmdbId 或 bangumiId 参数")
		}
	case "search":
		act.Action = "search"
		act.Query = firstNonEmpty("q", "query", "keyword")
		if act.Query == "" && subPath != "" {
			if unesc, uErr := url.PathUnescape(subPath); uErr == nil {
				act.Query = strings.TrimSpace(unesc)
			}
		}
		if act.Query == "" {
			return nil, errors.New("anikino://search 缺少 q 参数")
		}
	case "go", "nav", "tab":
		act.Action = "go"
		target := subPath
		if target == "" {
			target = strings.ToLower(firstNonEmpty("target", "tab", "page"))
		}
		if idx := strings.IndexByte(target, '/'); idx >= 0 {
			target = target[:idx]
		}
		switch target {
		case "home", "library", "favorites", "history", "sources", "settings", "plugins", "downloads":
			act.Target = target
		default:
			return nil, fmt.Errorf("不支持的页面直达目标：%s", target)
		}
	case "plugin", "install-plugin":
		if host == "plugin" && subPath != "" && subPath != "install" {
			return nil, fmt.Errorf("不支持的插件操作：%s", subPath)
		}
		act.Action = "plugin_install"
		act.PluginID = firstNonEmpty("id", "pluginId", "plugin")
		act.PluginURL = firstNonEmpty("url", "link", "package")
		act.URL = "" // 清空直链播放字段避免歧义
		if act.PluginID == "" && act.PluginURL == "" {
			return nil, errors.New("anikino://plugin/install 缺少 id 或 url 参数")
		}
		if act.PluginURL != "" {
			pu, pErr := url.Parse(act.PluginURL)
			if pErr != nil || (pu.Scheme != "https" && pu.Scheme != "http") || pu.Host == "" {
				return nil, errors.New("插件下载链接仅支持有效的 http/https 地址")
			}
		}
	case "source", "add-source":
		if host == "source" && subPath != "" && subPath != "add" {
			return nil, fmt.Errorf("不支持的播放源操作：%s", subPath)
		}
		act.Action = "source_add"
		act.SourceType = strings.TrimSpace(firstNonEmpty("type", "sourceType"))
		act.SourceName = strings.TrimSpace(firstNonEmpty("name", "title"))
		act.SourceURL = strings.TrimSpace(firstNonEmpty("url", "server", "host"))
		act.Username = strings.TrimSpace(firstNonEmpty("username", "user"))
		act.URL = "" // 避免误入直链播放
		if act.SourceType == "" && act.SourceURL == "" && act.SourceName == "" {
			return nil, errors.New("anikino://source/add 至少需要 type、name 或 url 参数")
		}
	case "control", "player":
		act.Action = "control"
		cmd := subPath
		if cmd == "" {
			cmd = strings.ToLower(firstNonEmpty("cmd", "command", "action"))
		}
		if idx := strings.IndexByte(cmd, '/'); idx >= 0 {
			cmd = cmd[:idx]
		}
		switch cmd {
		case "toggle", "play", "pause", "next", "prev", "seek", "mute", "volume", "stop":
			act.Command = cmd
		default:
			return nil, fmt.Errorf("不支持的播放控制指令：%s", cmd)
		}
		if valStr := firstNonEmpty("value", "v", "pos"); valStr != "" {
			if v, pErr := strconv.ParseFloat(valStr, 64); pErr == nil {
				act.Value = v
				act.HasValue = true
			}
		}
		if deltaStr := firstNonEmpty("delta", "offset", "by"); deltaStr != "" {
			if v, pErr := strconv.ParseFloat(deltaStr, 64); pErr == nil {
				act.Delta = v
				act.HasDelta = true
			}
		}
		if cmd == "seek" && !act.HasValue && !act.HasDelta {
			return nil, errors.New("anikino://control/seek 缺少 pos 或 delta 参数")
		}
		if cmd == "volume" && !act.HasValue && !act.HasDelta {
			return nil, errors.New("anikino://control/volume 缺少 value 或 delta 参数")
		}
	default:
		// 若省略 host 但携带了 url 参数，按 play 处理
		if act.URL != "" {
			act.Action = "play"
		} else {
			return nil, fmt.Errorf("未知的协议动作：%s", act.Action)
		}
	}
	return act, nil
}

// HandleOpenFiles 处理系统右键「打开方式」或直接拖入窗口的视频、.strm、外挂字幕或 XML 弹幕文件。
func (a *App) HandleOpenFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	videoExts := map[string]bool{
		".mkv": true, ".mp4": true, ".webm": true, ".mov": true,
		".avi": true, ".ts": true, ".m2ts": true, ".flv": true, ".m4v": true, ".strm": true, ".iso": true,
	}
	subExts := map[string]bool{
		".ass": true, ".ssa": true, ".srt": true, ".sup": true, ".vtt": true,
	}
	var videoPath, subPath, xmlPath string
	for _, p := range paths {
		clean := strings.TrimSpace(p)
		if clean == "" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(clean))
		switch {
		case videoExts[ext] && videoPath == "":
			videoPath = clean
		case subExts[ext] && subPath == "":
			subPath = clean
		case ext == ".xml" && xmlPath == "":
			xmlPath = clean
		}
	}

	if videoPath != "" {
		target := videoPath
		if strings.EqualFold(filepath.Ext(target), ".strm") {
			if resolved, err := local.ResolveSTRMTarget(target); err == nil {
				target = resolved
			}
		} else if strings.EqualFold(filepath.Ext(target), ".iso") && a.stream != nil {
			target = a.stream.BlurayISOURL(target)
		}
		title := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
		q := url.Values{}
		q.Set("url", target)
		q.Set("title", title)
		if subPath != "" {
			q.Set("sub", subPath)
		}
		a.HandleDeepLink("anikino://play?" + q.Encode())
		return
	}

	if subPath != "" && a.player.GetPlaybackState().Active {
		_ = a.player.LoadExternalSubtitle(subPath)
		return
	}

	if xmlPath != "" && a.player.GetPlaybackState().Active {
		req := a.beginDM()
		defer a.setDMStatus(req, "empty")
		if comments, err := danmaku.ParseXMLFile(xmlPath); err == nil && len(comments) > 0 {
			_ = a.applyDM(req, comments, xmlPath, "", "", 0, false, 0)
		}
	}
}

// HandleDeepLink 处理来自系统的 anikino:// 唤起请求，将主窗口前置并通知前端执行。
func (a *App) HandleDeepLink(rawURL string) {
	act, err := ParseDeepLink(rawURL)
	if err != nil {
		log.Printf("[AniKino] 忽略无效的协议唤起 %q：%v", rawURL, err)
		return
	}
	log.Printf("[AniKino] 收到协议唤起：action=%s source=%s item=%s", act.Action, act.Source, act.ItemID)

	a.dlMu.Lock()
	a.pendingDeepLink = act
	a.dlMu.Unlock()

	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		w.Show()
		w.Focus()
		_ = deepLinkEvent.Emit(w, *act)
	}
}

// ConsumePendingDeepLink 消费并清空待处理的协议唤起请求（用于冷启动时前端挂载后主动拉取）。
func (a *App) ConsumePendingDeepLink() *model.DeepLinkAction {
	a.dlMu.Lock()
	defer a.dlMu.Unlock()
	act := a.pendingDeepLink
	a.pendingDeepLink = nil
	return act
}

// PlayDirectURL 直接通过内置 libmpv 播放任意视频流 URL 或本地文件路径（供 anikino://play 协议使用）。
func (a *App) PlayDirectURL(rawURL, title, subURL string, startSec float64, presetID string) error {
	// 直链、文件打开和普通切集共用同一个取消序号。
	seq := a.player.BeginPlayback()
	defer a.player.EndTransition(seq)
	target := strings.TrimSpace(rawURL)
	if target == "" {
		return errors.New("播放地址不能为空")
	}
	cfg, err := a.store.GetSettings()
	if err != nil {
		cfg = model.DefaultSettings()
	}
	if presetID == "" {
		presetID = "original"
	}
	if strings.TrimSpace(title) == "" {
		if u, err := url.Parse(target); err == nil && u.Path != "" {
			title = filepath.Base(u.Path)
		} else {
			title = filepath.Base(target)
		}
		if title == "" || title == "." || title == "/" {
			title = "外部直链播放"
		}
	}
	var subs []model.SubtitleTrack
	if s := strings.TrimSpace(subURL); s != "" {
		subs = append(subs, model.SubtitleTrack{URL: s, Title: filepath.Base(s)})
	}

	target, mpvHTTPProxy := a.resolvePlayTargetAndProxy(target, cfg, model.MediaSource{})

	return a.player.Play(player.PlayRequest{
		Session: seq,
		OnStarted: func() {
			a.dmMu.Lock()
			a.dmRequest = danmakuRequest{token: a.player.PlaybackToken()}
			a.curDmSourceID, a.curDmItemID = "", ""
			a.curDmSeason, a.curDmEpisode, a.curDmEpIndex = 0, 0, -1
			a.curDmEpID = "direct"
			a.curDmXML = ""
			a.curDmComments = nil
			a.curDmAPIURL = ""
			a.curDmAPIKey = ""
			a.curDmAPIEp = 0
			a.curDmOffset = 0
			a.dmMu.Unlock()
			a.setNowPlayingMeta(title, "AniKino", "本地 / 直链播放", "", "", "", "", "", presetID)
		},
		Title:        title,
		SourceID:     "direct",
		ItemID:       "direct",
		EpisodeID:    "direct",
		TargetURL:    target,
		HTTPProxy:    mpvHTTPProxy,
		Subtitles:    subs,
		StartSec:     startSec,
		PresetID:     presetID,
		Settings:     cfg,
		WindowHandle: a.mainWindowHandle(),
		OnProgress: func(_, _ float64) {
			a.syncNowPlayingState(false)
		},
		OnFinished: func(_, _ float64, _ bool) {
			if a.player.IsCurrent(seq) {
				a.clearNowPlaying()
			}
		},
	})
}

// GetURLSchemeStatus 查询 anikino:// 自定义协议在当前系统的注册状态。
func (a *App) GetURLSchemeStatus() model.URLSchemeStatus {
	return model.URLSchemeStatus{
		Scheme:     "anikino",
		Registered: mygo.App.IsURLSchemeRegistered("anikino"),
	}
}

// RegisterURLScheme 手动重新将当前应用注册为 anikino:// 协议默认处理程序。
func (a *App) RegisterURLScheme() error {
	return mygo.App.RegisterURLScheme("anikino")
}

// shouldShowDonatePrompt 根据累计完整看完集数、终身最多 3 次上限与动态冷却期判断是否弹出感谢提示。
func shouldShowDonatePrompt(st model.DonatePromptState, now time.Time) bool {
	// 终身最多提醒 3 次，分别对应累计看完 10 / 30 / 60 集里程碑
	milestones := []int{10, 30, 60}
	if st.PromptCount < 0 || st.PromptCount >= len(milestones) {
		return false
	}
	if st.CompletedEpisodes < milestones[st.PromptCount] {
		return false
	}
	if st.NextAllowedAt > 0 && now.UnixMilli() < st.NextAllowedAt {
		return false
	}
	return true
}

// CheckDonatePrompt 在用户退出播放器回到主界面时调用，满足观影里程碑与防打扰频控时返回展示状态。
func (a *App) CheckDonatePrompt() model.DonatePromptStatus {
	st, err := a.store.GetDonatePromptState()
	if err != nil {
		return model.DonatePromptStatus{}
	}
	now := time.Now()
	if !shouldShowDonatePrompt(st, now) {
		return model.DonatePromptStatus{
			ShouldShow:      false,
			WatchedEpisodes: st.CompletedEpisodes,
		}
	}
	st.PromptCount++
	st.LastPromptAt = now.UnixMilli()
	// 弹出即默认写入 7 天冷却，防止异常关闭未回调导致短时间重复弹出
	st.NextAllowedAt = now.Add(7 * 24 * time.Hour).UnixMilli()
	_ = a.store.SaveDonatePromptState(st)
	return model.DonatePromptStatus{
		ShouldShow:      true,
		WatchedEpisodes: st.CompletedEpisodes,
	}
}

// RecordDonatePromptAction 记录用户在感谢/捐赠弹窗中的选择（support 冷却 14 天，later 冷却 7 天）。
func (a *App) RecordDonatePromptAction(action string) error {
	st, err := a.store.GetDonatePromptState()
	if err != nil {
		return err
	}
	now := time.Now()
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "support":
		st.NextAllowedAt = now.Add(14 * 24 * time.Hour).UnixMilli()
	default:
		st.NextAllowedAt = now.Add(7 * 24 * time.Hour).UnixMilli()
	}
	return a.store.SaveDonatePromptState(st)
}

// CleanupOrphanDatabase 手动触发清理已删除播放源残留的无关联数据库记录；
// 若当前正在扫描/刮削或播放视频，则主动拒绝以防止中途清理干扰写入。
func (a *App) CleanupOrphanDatabase() (model.DBCleanupReport, error) {
	if active, _ := a.hasActiveScans(); active {
		return model.DBCleanupReport{}, errors.New("当前有媒体库正在扫描或刮削，请等待完成后再清理数据库")
	}
	if a.player != nil && a.player.GetPlaybackState().Active {
		return model.DBCleanupReport{}, errors.New("当前正在播放视频，请停止播放后再清理数据库")
	}
	if !a.dbCleanupRunning.CompareAndSwap(false, true) {
		return model.DBCleanupReport{}, errors.New("数据库清理正在进行中，请稍候")
	}
	defer a.dbCleanupRunning.Store(false)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return a.store.CleanupOrphanRecords(ctx)
}
