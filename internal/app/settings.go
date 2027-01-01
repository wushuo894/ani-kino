package app

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/logger"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/sysinfo"
	"github.com/wushuo894/ani-kino/internal/webdavsync"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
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

// logDiagnosticHardware 复用已缓存的硬件探测，后台执行以免硬件查询拖慢窗口启动。
func logDiagnosticHardware() {
	hw := sysinfo.Detect()
	log.Printf("[AniKino][Hardware] os=%q model=%q cpu=%q gpu=%q memory=%q",
		hw.Platform, hw.Model, hw.CPU, hw.GPU, hw.Memory)
}

// logDiagnosticSettings 仅输出排障所需的设置，不打印配置对象、凭据或地址。
func logDiagnosticSettings(reason string, cfg model.AppSettings) {
	log.Printf("[AniKino][Config] %s version=%q platform=%s/%s libmpvConfigured=%t hwdec=%q anime4k=%q hdrMode=%q interpolation=%t audioPassthrough=%t",
		reason, model.CurrentAppVersion(), runtime.GOOS, runtime.GOARCH, cfg.LibmpvPath != "", cfg.HwdecMode,
		cfg.Anime4KMode, model.NormalizeHDRMode(cfg.HDRMode), cfg.Interpolation, cfg.AudioPassthrough)
	log.Printf("[AniKino][Config] %s cacheMode=%q demuxerCacheMB=%d multiThread=%t streamConns=%d proxyEnabled=%t seekStepSec=%d autoPlayNext=%t danmaku=%t onlineDanmaku=%t enabledDanmakuSources=%d",
		reason, cfg.CacheMode, cfg.DemuxerCacheMB, cfg.MultiThreadStream, cfg.MultiThreadConns,
		cfg.ProxyEnabled, cfg.SeekStepSec, cfg.AutoPlayNext, cfg.DanmakuEnabled,
		cfg.DanmakuAPIEnabled, len(collectEnabledDanmakuSources(cfg)))
}

// SaveSettings 保存全局应用与播放器设置。
func (a *App) SaveSettings(cfg model.AppSettings) error {
	_, err := a.saveSettings(cfg, nil)
	return err
}

// SaveSettingsEdit 根据页面打开时的值判断主题和代理有没有被用户编辑。
func (a *App) SaveSettingsEdit(cfg, base model.AppSettings) (model.AppSettings, error) {
	return a.saveSettings(cfg, &base)
}

func (a *App) saveSettings(cfg model.AppSettings, base *model.AppSettings) (model.AppSettings, error) {
	a.cloudSettingsMu.Lock()
	before, err := a.store.GetSettings()
	if err != nil {
		a.cloudSettingsMu.Unlock()
		return cfg, err
	}
	if base != nil {
		theme, proxy := themeProxyChanges(*base, cfg)
		applyThemeAndProxy(&cfg, before, !theme, !proxy)
	}
	if err := netproxy.ValidateSettings(cfg); err != nil {
		a.cloudSettingsMu.Unlock()
		return cfg, err
	}
	// 只校验本次改动的路径，旧版留下的无效值仍允许保存其他设置或清空路径。
	if strings.TrimSpace(cfg.LibmpvPath) != strings.TrimSpace(before.LibmpvPath) {
		if err := player.ValidateLibmpvPath(cfg.LibmpvPath); err != nil {
			a.cloudSettingsMu.Unlock()
			return cfg, err
		}
	}
	target := ""
	if syncCfg, err := a.store.GetWebDAVSyncConfig(); err == nil && webdavsync.IsConfigured(syncCfg) {
		target = syncTargetKey(syncCfg)
	}
	err = a.store.SaveSettingsWithCloudEdits(cfg, target, pendingThemeProxyEdits(before, cfg))
	a.cloudSettingsMu.Unlock()
	if err != nil {
		return cfg, err
	}
	logDiagnosticSettings("settings-saved", cfg)
	netproxy.Configure(cfg)
	if a.stream != nil {
		a.stream.SetMaxCacheMB(cfg.ImageCacheMaxMB)
		a.stream.EnforceCacheLimitAsync()
	}
	a.syncTray(cfg.EnableTray)
	a.syncDownloaderConfig(cfg)
	if a.player != nil {
		a.player.ApplyAVRuntimeSettings(cfg)
	}
	// 若当前正在播放且已加载弹幕，递增版本号让前端 Canvas 即时热更新弹幕区域/字号/透明度/速度/屏蔽规则
	a.dmMu.Lock()
	if len(a.curDmComments) > 0 {
		a.curDmVersion++
	}
	a.dmMu.Unlock()
	// 仅修改快捷键等本机设置时，不新建上传任务，也不推迟已有的待传任务。
	if webdavsync.CloudSettingsChanged(before, cfg) {
		a.scheduleAutoWebDAVPush("save-settings")
	}
	return cfg, nil
}

// TestProxy 测试指定代理地址连通性并返回响应延迟（毫秒）。
func (a *App) TestProxy(proxyURL string) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return netproxy.TestConnectivity(ctx, proxyURL)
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

// ClearImageCache 清空本地图片缓存，并在非播放状态下同步清理媒体临时字体与缩略图缓存。
func (a *App) ClearImageCache() error {
	if a.player != nil {
		a.player.ClearMediaTempCache()
	}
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
		version := curVer
		var notes, publishedAt, releaseURL string
		if up != nil {
			version = strings.TrimPrefix(up.Version, "v")
			notes = strings.TrimSpace(up.Notes)
			if !up.Date.IsZero() {
				publishedAt = up.Date.Format("2006-01-02")
			}
		}
		// 发行说明缺失时按同一版本标签补取正文，下载与校验仍由原更新数据决定。
		if err == nil && notes == "" && version != "" {
			notesCtx, cancelNotes := context.WithTimeout(ctx, 3*time.Second)
			tag := "v" + strings.TrimPrefix(version, "v")
			releasedVersion, body, date, page, fetchErr := fetchGitHubRelease(notesCtx, "tags/"+url.PathEscape(tag))
			cancelNotes()
			if fetchErr == nil && releasedVersion == strings.TrimPrefix(version, "v") {
				notes, releaseURL = body, page
				if publishedAt == "" {
					publishedAt = date
				}
			}
		}
		a.updMu.Lock()
		defer a.updMu.Unlock()
		if err != nil {
			a.updStatus.State = "error"
			a.updStatus.Error = fmt.Sprintf("检查更新失败：%v", err)
			return a.updStatus
		}
		a.updStatus.LatestVersion = version
		a.updStatus.ReleaseNotes = notes
		a.updStatus.PublishedAt = publishedAt
		if releaseURL != "" {
			a.updStatus.ReleaseURL = releaseURL
		}
		if up == nil {
			a.updStatus.State = "uptodate"
			return a.updStatus
		}
		a.pendingUpd = up
		a.updStatus.State = "available"
		return a.updStatus
	}

	// 开发版 / 未启用签名更新的构建：回退探测 GitHub Releases API，仍可在自定义弹窗中查看版本动态
	latest, notes, pubDate, htmlURL, err := fetchGitHubRelease(ctx, "latest")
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
	a.shutdown()
	mygo.App.Relaunch()
}

// fetchGitHubRelease 读取最新发布或指定标签的版本号与 Markdown 正文。
func fetchGitHubRelease(ctx context.Context, releasePath string) (version, notes, pubDate, htmlURL string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/wushuo894/ani-kino/releases/"+releasePath, nil)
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
	backup := model.ConfigBackup{
		Settings: model.DefaultSettings(),
	}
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
		} else {
			netproxy.Configure(backup.Settings)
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
	// 播放源摘要只保留排查配置所需的标识、类型和配置状态。
	redactedSources := make([]map[string]any, 0, len(sources))
	for _, s := range sources {
		redactedSources = append(redactedSources, map[string]any{
			"id":            s.ID,
			"type":          s.Type,
			"hasURL":        s.URL != "",
			"skipTlsVerify": s.SkipTLSVerify,
			"hasProxy":      s.ProxyURL != "",
			"hasAuth":       s.Token != "" || s.APIKey != "" || s.Password != "",
			"localPathCnt":  len(s.LocalPaths),
		})
	}
	// 清除已知凭据、地址和本机目录，同时保留启用状态及播放器选项。
	cfg.LibmpvPath = ""
	cfg.ScreenshotDir = ""
	cfg.DownloadDir = ""
	cfg.DownloadMovieTemplate = ""
	cfg.DownloadSeriesTemplate = ""
	cfg.ProxyURL = ""
	cfg.ProxyNoProxy = ""
	cfg.AISubBaseURL = ""
	cfg.AISubAPIKey = ""
	cfg.TMDBAPIKey = ""
	cfg.BangumiToken = ""
	for i := range cfg.DanmakuAPISources {
		cfg.DanmakuAPISources[i].URL = ""
		cfg.DanmakuAPISources[i].APIKey = ""
	}
	st.LibmpvPath = ""
	st.DownloadError = ""
	st.CurrentTitle = ""

	writeJSONEntry("system-info.json", map[string]any{
		"appVersion":    a.GetAppVersion(),
		"goVersion":     runtime.Version(),
		"os":            runtime.GOOS,
		"arch":          runtime.GOARCH,
		"exportedAt":    time.Now().Format(time.RFC3339),
		"playerStatus":  st,
		"sourceSummary": redactedSources,
	})
	writeJSONEntry("settings-redacted.json", cfg)

	if entries, err := os.ReadDir(a.paths.LogDir); err == nil {
		for _, e := range entries {
			if !e.Type().IsRegular() || !logger.IsDiagnosticLog(e.Name()) {
				continue
			}
			full := filepath.Join(a.paths.LogDir, e.Name())
			srcFile, err := os.Open(full)
			if err != nil {
				continue
			}
			if w, err := zw.Create("logs/" + e.Name()); err == nil {
				_ = logger.CopyDiagnosticLog(w, srcFile)
			}
			_ = srcFile.Close()
		}
	}
	log.Printf("[AniKino] 已导出诊断包：%s", savePath)
	return savePath, nil
}

// WindowToggleMaximize 切换主窗口最大化/还原状态。
func (a *App) WindowToggleMaximize() {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w == nil || w.IsDestroyed() {
		return
	}
	// 若窗口仍处于全屏态（如 Windows 移除 WS_THICKFRAME 或 Linux GTK fullscreen），先退出全屏恢复可缩放边框
	if a.isFullscreen.Load() || w.IsFullScreen() {
		go w.SetFullScreen(false)
		return
	}
	w.ToggleMaximize()
}

// GetAppVersion 返回当前应用版本号。
func (a *App) GetAppVersion() string {
	if v := strings.TrimPrefix(strings.TrimSpace(mygo.App.Version()), "v"); v != "" {
		model.SetAppVersion(v)
		return v
	}
	return model.CurrentAppVersion()
}

// GetStreamBaseURL 返回当前本地回环流媒体与图片缓存服务根地址，供前端持久化缓存重映射图片端口。
func (a *App) GetStreamBaseURL() string {
	if a.stream == nil {
		return ""
	}
	return a.stream.BaseURL()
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
