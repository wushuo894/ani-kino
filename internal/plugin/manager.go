package plugin

import (
	"archive/zip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/source"
)

const (
	// PackageExt 是 AniKino 官方插件/扩展包后缀名（标准 ZIP 容器）。
	PackageExt = ".akpkg"
	// DefaultStoreURL 是官方插件源索引默认地址。
	DefaultStoreURL = "https://ani-kino-plugins-sources.wushuo.top/plugins.json"

	maxPackageBytes    = 50 << 20 // 单个 .akpkg 包上限 50 MiB
	maxExtractFileSize = 20 << 20 // 包内单文件上限 20 MiB
)

type pluginStateRecord struct {
	Enabled     bool   `json:"enabled"`
	InstalledAt int64  `json:"installedAt"`
	UpdatedAt   int64  `json:"updatedAt"`
	SourceRepo  string `json:"sourceRepo,omitempty"`
}

type pluginStateFile struct {
	Plugins map[string]pluginStateRecord `json:"plugins"`
}

type loadedPlugin struct {
	info     model.InstalledPlugin
	dir      string
	adapter  *SourceAdapter
	scraper  *ScraperAdapter
	subtitle *SubtitleAdapter
	themeCSS string
}

// Manager 负责本地 .akpkg 插件的发现、生命周期管理、热重载、安全安装以及远端插件商店同步。
type Manager struct {
	dir        string
	statePath  string
	appVersion string
	registry   *source.Registry
	imageProxy ImageProxyFunc

	mu             sync.RWMutex
	plugins        map[string]*loadedPlugin
	state          map[string]pluginStateRecord
	configFallback func(pluginID string, cfg map[string]string)
}

// SetConfigFallback 注册运行态插件配置兜底钩子（如 Bangumi 刮削插件自动复用全局 Bangumi Token）。
func (m *Manager) SetConfigFallback(fn func(pluginID string, cfg map[string]string)) {
	m.mu.Lock()
	m.configFallback = fn
	m.mu.Unlock()
}

func (m *Manager) runtimePluginConfig(pluginID string) map[string]string {
	cfg, _ := m.GetPluginConfig(pluginID)
	if cfg == nil {
		cfg = map[string]string{}
	}
	m.mu.RLock()
	fb := m.configFallback
	m.mu.RUnlock()
	if fb != nil {
		fb(pluginID, cfg)
	}
	return cfg
}

// NewManager 创建插件管理器并确保插件目录就绪。
func NewManager(pluginsDir, appVersion string, registry *source.Registry, imageProxy ImageProxyFunc) *Manager {
	_ = os.MkdirAll(pluginsDir, 0o700)
	m := &Manager{
		dir:        pluginsDir,
		statePath:  filepath.Join(pluginsDir, "state.json"),
		appVersion: strings.TrimSpace(appVersion),
		registry:   registry,
		imageProxy: imageProxy,
		plugins:    make(map[string]*loadedPlugin),
		state:      make(map[string]pluginStateRecord),
	}
	m.loadState()
	return m
}

// LoadAll 扫描插件目录并加载所有已安装插件（启用的媒体源插件会自动注册到 Registry）。
func (m *Manager) LoadAll() {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "_tmp_") {
			continue
		}
		pluginDir := filepath.Join(m.dir, entry.Name())
		manifestPath := filepath.Join(pluginDir, "plugin.json")
		if _, statErr := os.Stat(manifestPath); statErr != nil {
			continue
		}
		if err := m.loadOne(pluginDir, ""); err != nil {
			log.Printf("[AniKino][Plugin] 加载插件目录 %s 失败：%v", entry.Name(), err)
		}
	}
}

func (m *Manager) loadOne(pluginDir, sourceRepo string) error {
	manifest, err := readManifestFile(filepath.Join(pluginDir, "plugin.json"))
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// 若之前加载过同 ID 插件，先注销其旧适配器
	if old, ok := m.plugins[manifest.ID]; ok && old.adapter != nil && m.registry != nil {
		m.registry.Unregister(old.adapter.sourceType)
	}

	now := time.Now().UnixMilli()
	rec, exists := m.state[manifest.ID]
	stateDirty := false
	if !exists {
		rec = pluginStateRecord{
			Enabled:     true,
			InstalledAt: now,
			UpdatedAt:   now,
			SourceRepo:  sourceRepo,
		}
		stateDirty = true
	} else if sourceRepo != "" && rec.SourceRepo != sourceRepo {
		rec.SourceRepo = sourceRepo
		stateDirty = true
	}
	if stateDirty {
		m.state[manifest.ID] = rec
		m.saveStateLocked()
	}

	lp := &loadedPlugin{
		dir: pluginDir,
		info: model.InstalledPlugin{
			Manifest:    manifest,
			Enabled:     rec.Enabled,
			IconDataURL: readIconDataURL(pluginDir, manifest.Icon),
			InstalledAt: rec.InstalledAt,
			UpdatedAt:   rec.UpdatedAt,
			SourceRepo:  rec.SourceRepo,
		},
	}

	if !IsCompatible(m.appVersion, manifest.MinVersion) {
		lp.info.Error = fmt.Sprintf("需要 AniKino %s 或更高版本（当前 %s）", manifest.MinVersion, m.appVersion)
		m.plugins[manifest.ID] = lp
		return nil
	}

	if rec.Enabled {
		m.activateLocked(lp)
	}
	m.plugins[manifest.ID] = lp
	return nil
}

func (m *Manager) activateLocked(lp *loadedPlugin) {
	lp.info.Loaded = false
	lp.info.Error = ""
	lp.adapter = nil
	lp.scraper = nil
	lp.subtitle = nil
	lp.themeCSS = ""

	switch strings.ToLower(strings.TrimSpace(lp.info.Manifest.Type)) {
	case "source":
		// 仅校验入口脚本存在，不急切创建 goja 虚拟机，待首次实际调用时懒加载以加快应用启动
		entry := strings.TrimSpace(lp.info.Manifest.Entry)
		if entry == "" {
			entry = "index.js"
		}
		entryPath := filepath.Join(lp.dir, filepath.Clean(entry))
		rel, err := filepath.Rel(lp.dir, entryPath)
		if err != nil || strings.HasPrefix(rel, "..") {
			lp.info.Error = fmt.Sprintf("非法的插件入口路径：%s", entry)
			return
		}
		if info, statErr := os.Stat(entryPath); statErr != nil || info.IsDir() {
			lp.info.Error = fmt.Sprintf("缺少插件入口脚本：%s", entry)
			return
		}
		adapter := NewSourceAdapter(lp.info.Manifest, lp.dir, m.imageProxy)
		lp.adapter = adapter
		lp.info.Loaded = true
		if m.registry != nil {
			m.registry.Register(adapter)
		}
	case "scraper":
		// 仅校验入口脚本存在，VM 池待首次实际刮削时按需懒加载
		entry := strings.TrimSpace(lp.info.Manifest.Entry)
		if entry == "" {
			entry = "index.js"
		}
		entryPath := filepath.Join(lp.dir, filepath.Clean(entry))
		rel, err := filepath.Rel(lp.dir, entryPath)
		if err != nil || strings.HasPrefix(rel, "..") {
			lp.info.Error = fmt.Sprintf("非法的插件入口路径：%s", entry)
			return
		}
		if info, statErr := os.Stat(entryPath); statErr != nil || info.IsDir() {
			lp.info.Error = fmt.Sprintf("缺少插件入口脚本：%s", entry)
			return
		}
		pid := lp.info.Manifest.ID
		lp.scraper = NewScraperAdapter(lp.info.Manifest, lp.dir, func() map[string]string {
			return m.runtimePluginConfig(pid)
		})
		lp.info.Loaded = true
	case "subtitle":
		entry := strings.TrimSpace(lp.info.Manifest.Entry)
		if entry == "" {
			entry = "index.js"
		}
		entryPath := filepath.Join(lp.dir, filepath.Clean(entry))
		rel, err := filepath.Rel(lp.dir, entryPath)
		if err != nil || strings.HasPrefix(rel, "..") {
			lp.info.Error = fmt.Sprintf("非法的插件入口路径：%s", entry)
			return
		}
		if info, statErr := os.Stat(entryPath); statErr != nil || info.IsDir() {
			lp.info.Error = fmt.Sprintf("缺少插件入口脚本：%s", entry)
			return
		}
		pid := lp.info.Manifest.ID
		lp.subtitle = NewSubtitleAdapter(lp.info.Manifest, lp.dir, func() map[string]string {
			return m.runtimePluginConfig(pid)
		})
		lp.info.Loaded = true
	case "theme":
		cssText, err := readThemeCSS(lp.dir, lp.info.Manifest.Style)
		if err != nil {
			lp.info.Error = err.Error()
			return
		}
		// 主题插件互斥：同一时间仅保留一个生效的主题，仅当存在其他启用主题时才更新落盘
		changed := false
		for id, other := range m.plugins {
			if id == lp.info.Manifest.ID || other == nil {
				continue
			}
			if strings.EqualFold(other.info.Manifest.Type, "theme") && other.info.Enabled {
				other.info.Enabled = false
				other.info.Loaded = false
				other.themeCSS = ""
				if rec, ok := m.state[id]; ok {
					rec.Enabled = false
					m.state[id] = rec
				}
				changed = true
			}
		}
		if changed {
			m.saveStateLocked()
		}
		lp.themeCSS = cssText
		lp.info.Loaded = true
	default:
		lp.info.Loaded = true
	}
}

// GetActiveTheme 返回当前已启用并成功加载的主题插件 CSS 内容（未启用主题插件时返回 nil）。
func (m *Manager) GetActiveTheme() *model.ActiveThemePlugin {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, lp := range m.plugins {
		if lp != nil && strings.EqualFold(lp.info.Manifest.Type, "theme") && lp.info.Enabled && lp.info.Loaded && lp.themeCSS != "" {
			return &model.ActiveThemePlugin{
				PluginID: lp.info.Manifest.ID,
				Name:     lp.info.Manifest.Name,
				Version:  lp.info.Manifest.Version,
				CSS:      lp.themeCSS,
			}
		}
	}
	return nil
}

// ListInstalled 返回所有已安装插件列表（按名称排序）。
func (m *Manager) ListInstalled() []model.InstalledPlugin {
	m.mu.RLock()
	out := make([]model.InstalledPlugin, 0, len(m.plugins))
	for _, lp := range m.plugins {
		out = append(out, lp.info)
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Manifest.Name) < strings.ToLower(out[j].Manifest.Name)
	})
	return out
}

// ListEnabledSourceMetas 返回所有已启用且成功加载的媒体源插件元信息，供前端动态渲染「添加播放源」表单。
func (m *Manager) ListEnabledSourceMetas() []model.PluginSourceMeta {
	m.mu.RLock()
	out := make([]model.PluginSourceMeta, 0)
	for _, lp := range m.plugins {
		if !lp.info.Enabled || !lp.info.Loaded || lp.adapter == nil {
			continue
		}
		mf := lp.info.Manifest
		out = append(out, model.PluginSourceMeta{
			PluginID:     mf.ID,
			SourceType:   lp.adapter.sourceType,
			Name:         mf.Name,
			Description:  mf.Description,
			Version:      mf.Version,
			IconDataURL:  lp.info.IconDataURL,
			Capabilities: mf.Capabilities,
			Fields:       mf.Params.Fields,
		})
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// ListEnabledScrapers 返回所有已启用且成功加载的刮削插件适配器（按名称稳定排序）。
func (m *Manager) ListEnabledScrapers() []*ScraperAdapter {
	m.mu.RLock()
	out := make([]*ScraperAdapter, 0)
	for _, lp := range m.plugins {
		if lp.info.Enabled && lp.info.Loaded && lp.scraper != nil {
			out = append(out, lp.scraper)
		}
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].manifest.Name) < strings.ToLower(out[j].manifest.Name)
	})
	return out
}

// ListEnabledScraperMetas 返回所有已启用且成功加载的刮削插件元信息。
func (m *Manager) ListEnabledScraperMetas() []model.PluginScraperMeta {
	m.mu.RLock()
	out := make([]model.PluginScraperMeta, 0)
	for _, lp := range m.plugins {
		if !lp.info.Enabled || !lp.info.Loaded || lp.scraper == nil {
			continue
		}
		mf := lp.info.Manifest
		out = append(out, model.PluginScraperMeta{
			ID:          mf.ID,
			Name:        mf.Name,
			Description: mf.Description,
			Version:     mf.Version,
			Builtin:     false,
			Configured:  true,
			IconDataURL: lp.info.IconDataURL,
			Fields:      mf.Params.Fields,
		})
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// ListEnabledSubtitleProviders 返回所有已启用且成功加载的在线字幕插件适配器。
func (m *Manager) ListEnabledSubtitleProviders() []*SubtitleAdapter {
	m.mu.RLock()
	out := make([]*SubtitleAdapter, 0)
	for _, lp := range m.plugins {
		if lp.info.Enabled && lp.info.Loaded && lp.subtitle != nil {
			out = append(out, lp.subtitle)
		}
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].manifest.Name) < strings.ToLower(out[j].manifest.Name)
	})
	return out
}

// ListEnabledSubtitleMetas 返回所有已启用且成功加载的在线字幕插件元信息。
func (m *Manager) ListEnabledSubtitleMetas() []model.PluginSubtitleMeta {
	m.mu.RLock()
	out := make([]model.PluginSubtitleMeta, 0)
	for _, lp := range m.plugins {
		if !lp.info.Enabled || !lp.info.Loaded || lp.subtitle == nil {
			continue
		}
		mf := lp.info.Manifest
		out = append(out, model.PluginSubtitleMeta{
			ID:          mf.ID,
			Name:        mf.Name,
			Description: mf.Description,
			Version:     mf.Version,
			Builtin:     false,
			IconDataURL: lp.info.IconDataURL,
			Fields:      mf.Params.Fields,
		})
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// GetPluginConfig 读取指定插件的持久化配置，自动按 plugin.json 声明的默认值补全缺失项。
func (m *Manager) GetPluginConfig(pluginID string) (map[string]string, error) {
	m.mu.RLock()
	lp, ok := m.plugins[pluginID]
	if !ok {
		m.mu.RUnlock()
		return nil, fmt.Errorf("未找到插件：%s", pluginID)
	}
	dir := lp.dir
	fields := lp.info.Manifest.Params.Fields
	m.mu.RUnlock()

	out := make(map[string]string, len(fields))
	for _, f := range fields {
		if f.Key != "" && f.Default != "" {
			out[f.Key] = f.Default
		}
	}
	cfgPath := filepath.Join(dir, ".config.json")
	raw, err := os.ReadFile(cfgPath)
	if err == nil {
		var saved map[string]string
		if json.Unmarshal(raw, &saved) == nil {
			for k, v := range saved {
				out[k] = v
			}
		}
	}
	return out, nil
}

// SavePluginConfig 将插件参数配置安全落盘到插件目录的 .config.json（权限 0600）。
func (m *Manager) SavePluginConfig(pluginID string, values map[string]string) error {
	m.mu.RLock()
	lp, ok := m.plugins[pluginID]
	if !ok {
		m.mu.RUnlock()
		return fmt.Errorf("未找到插件：%s", pluginID)
	}
	dir := lp.dir
	m.mu.RUnlock()

	clean := make(map[string]string, len(values))
	for k, v := range values {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		clean[key] = strings.TrimSpace(v)
	}
	raw, err := json.MarshalIndent(clean, "", "  ")
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(dir, ".config.json")
	tmp := cfgPath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, cfgPath)
}

// SupportsDownload 判断指定播放源类型是否来自已启用且声明 download 能力的插件。
func (m *Manager) SupportsDownload(sourceType string) bool {
	key := strings.ToLower(strings.TrimSpace(sourceType))
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, lp := range m.plugins {
		if lp.adapter != nil && lp.adapter.sourceType == key && lp.info.Enabled && lp.info.Loaded {
			return lp.adapter.HasCapability("download")
		}
	}
	return false
}

// SetEnabled 启用或禁用指定插件，并立即同步注册/注销对应媒体源适配器。
func (m *Manager) SetEnabled(pluginID string, enabled bool) (model.InstalledPlugin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	lp, ok := m.plugins[pluginID]
	if !ok {
		return model.InstalledPlugin{}, fmt.Errorf("未找到插件：%s", pluginID)
	}
	rec := m.state[pluginID]
	rec.Enabled = enabled
	rec.UpdatedAt = time.Now().UnixMilli()
	m.state[pluginID] = rec
	m.saveStateLocked()

	lp.info.Enabled = enabled
	lp.info.UpdatedAt = rec.UpdatedAt

	if enabled {
		if !IsCompatible(m.appVersion, lp.info.Manifest.MinVersion) {
			lp.info.Loaded = false
			lp.info.Error = fmt.Sprintf("需要 AniKino %s 或更高版本", lp.info.Manifest.MinVersion)
			return lp.info, errors.New(lp.info.Error)
		}
		m.activateLocked(lp)
	} else {
		if lp.adapter != nil && m.registry != nil {
			m.registry.Unregister(lp.adapter.sourceType)
		}
		lp.adapter = nil
		lp.scraper = nil
		lp.subtitle = nil
		lp.themeCSS = ""
		lp.info.Loaded = false
		lp.info.Error = ""
	}
	return lp.info, nil
}

// Reload 热重载指定插件（重新读取磁盘上的 plugin.json 与入口脚本）。
func (m *Manager) Reload(pluginID string) (model.InstalledPlugin, error) {
	m.mu.RLock()
	lp, ok := m.plugins[pluginID]
	if !ok {
		m.mu.RUnlock()
		return model.InstalledPlugin{}, fmt.Errorf("未找到插件：%s", pluginID)
	}
	dir := lp.dir
	repo := lp.info.SourceRepo
	m.mu.RUnlock()

	if err := m.loadOne(dir, repo); err != nil {
		return model.InstalledPlugin{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.plugins[pluginID].info, nil
}

// Uninstall 卸载插件：注销适配器、移除插件目录并清理状态记录。
func (m *Manager) Uninstall(pluginID string) error {
	m.mu.Lock()
	lp, ok := m.plugins[pluginID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("未找到插件：%s", pluginID)
	}
	if lp.adapter != nil && m.registry != nil {
		m.registry.Unregister(lp.adapter.sourceType)
	}
	dir := lp.dir
	delete(m.plugins, pluginID)
	delete(m.state, pluginID)
	m.saveStateLocked()
	m.mu.Unlock()

	return os.RemoveAll(dir)
}

// InspectPackageFile 只读解析本地 .akpkg（或 .zip）中的 plugin.json 清单，返回插件信息、已安装状态与版本兼容性，不解压落盘。
func (m *Manager) InspectPackageFile(pkgPath string) (model.PluginPackagePreview, error) {
	info, err := os.Stat(pkgPath)
	if err != nil {
		return model.PluginPackagePreview{}, fmt.Errorf("无法读取插件包：%w", err)
	}
	if info.IsDir() {
		return model.PluginPackagePreview{}, errors.New("插件包路径不能是目录")
	}

	zr, err := zip.OpenReader(pkgPath)
	if err != nil {
		return model.PluginPackagePreview{}, fmt.Errorf("无法打开插件包：%w", err)
	}
	defer zr.Close()

	var manifestBytes []byte
	for _, f := range zr.File {
		name := filepath.ToSlash(strings.TrimPrefix(filepath.Clean(f.Name), "./"))
		if name == "plugin.json" {
			rc, oErr := f.Open()
			if oErr != nil {
				return model.PluginPackagePreview{}, oErr
			}
			manifestBytes, err = io.ReadAll(io.LimitReader(rc, 1<<20))
			_ = rc.Close()
			if err != nil {
				return model.PluginPackagePreview{}, err
			}
			break
		}
	}
	if len(manifestBytes) == 0 {
		return model.PluginPackagePreview{}, errors.New("插件包根目录缺少 plugin.json")
	}

	manifest, err := parseManifestBytes(manifestBytes)
	if err != nil {
		return model.PluginPackagePreview{}, err
	}

	preview := model.PluginPackagePreview{
		Manifest:    manifest,
		IconDataURL: readZipIconDataURL(zr.File, manifest.Icon),
		FileName:    filepath.Base(pkgPath),
		FileSize:    info.Size(),
		Compatible:  IsCompatible(m.appVersion, manifest.MinVersion),
	}
	if !preview.Compatible {
		preview.IncompatibleReason = fmt.Sprintf("插件「%s」需要 AniKino %s 或更高版本（当前 %s）", manifest.Name, manifest.MinVersion, m.appVersion)
	}

	m.mu.RLock()
	if existing, ok := m.plugins[manifest.ID]; ok && existing != nil {
		preview.Installed = true
		preview.InstalledVersion = existing.info.Manifest.Version
	}
	m.mu.RUnlock()

	return preview, nil
}

// InstallPackageFile 从本地 .akpkg（或 .zip）文件安全解压并安装/更新插件。
func (m *Manager) InstallPackageFile(pkgPath, sourceRepo string) (model.InstalledPlugin, error) {
	zr, err := zip.OpenReader(pkgPath)
	if err != nil {
		return model.InstalledPlugin{}, fmt.Errorf("无法打开插件包：%w", err)
	}
	defer zr.Close()

	// 先读取并校验根目录 plugin.json
	var manifestBytes []byte
	for _, f := range zr.File {
		name := filepath.ToSlash(strings.TrimPrefix(filepath.Clean(f.Name), "./"))
		if name == "plugin.json" {
			rc, oErr := f.Open()
			if oErr != nil {
				return model.InstalledPlugin{}, oErr
			}
			manifestBytes, err = io.ReadAll(io.LimitReader(rc, 1<<20))
			_ = rc.Close()
			if err != nil {
				return model.InstalledPlugin{}, err
			}
			break
		}
	}
	if len(manifestBytes) == 0 {
		return model.InstalledPlugin{}, errors.New("插件包根目录缺少 plugin.json")
	}

	manifest, err := parseManifestBytes(manifestBytes)
	if err != nil {
		return model.InstalledPlugin{}, err
	}
	if !IsCompatible(m.appVersion, manifest.MinVersion) {
		return model.InstalledPlugin{}, fmt.Errorf("插件 %s 需要 AniKino %s 或更高版本（当前 %s）", manifest.Name, manifest.MinVersion, m.appVersion)
	}

	// 解压到临时目录，确保原子替换，并保留原有 .kv.json 缓存
	tmpDir := filepath.Join(m.dir, fmt.Sprintf("_tmp_%s_%d", manifest.ID, time.Now().UnixNano()))
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return model.InstalledPlugin{}, err
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	for _, f := range zr.File {
		relName := filepath.Clean(f.Name)
		if relName == "." || strings.HasPrefix(relName, "..") || filepath.IsAbs(relName) {
			return model.InstalledPlugin{}, fmt.Errorf("插件包包含非法路径：%s", f.Name)
		}
		targetPath := filepath.Join(tmpDir, relName)
		relCheck, rErr := filepath.Rel(tmpDir, targetPath)
		if rErr != nil || strings.HasPrefix(relCheck, "..") {
			return model.InstalledPlugin{}, fmt.Errorf("插件包路径越界：%s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(targetPath, 0o700); err != nil {
				return model.InstalledPlugin{}, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
			return model.InstalledPlugin{}, err
		}
		rc, oErr := f.Open()
		if oErr != nil {
			return model.InstalledPlugin{}, oErr
		}
		outFile, cErr := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if cErr != nil {
			_ = rc.Close()
			return model.InstalledPlugin{}, cErr
		}
		_, copyErr := io.Copy(outFile, io.LimitReader(rc, maxExtractFileSize))
		_ = outFile.Close()
		_ = rc.Close()
		if copyErr != nil {
			return model.InstalledPlugin{}, copyErr
		}
	}

	finalDir := filepath.Join(m.dir, manifest.ID)
	// 若是升级覆盖，保留旧插件的 .kv.json 与 .config.json
	if oldKV, kvErr := os.ReadFile(filepath.Join(finalDir, ".kv.json")); kvErr == nil {
		_ = os.WriteFile(filepath.Join(tmpDir, ".kv.json"), oldKV, 0o600)
	}
	if oldCfg, cfgErr := os.ReadFile(filepath.Join(finalDir, ".config.json")); cfgErr == nil {
		_ = os.WriteFile(filepath.Join(tmpDir, ".config.json"), oldCfg, 0o600)
	}

	// 先注销旧版本适配器，再替换目录
	m.mu.Lock()
	if old, ok := m.plugins[manifest.ID]; ok && old.adapter != nil && m.registry != nil {
		m.registry.Unregister(old.adapter.sourceType)
	}
	m.mu.Unlock()

	_ = os.RemoveAll(finalDir)
	if err := os.Rename(tmpDir, finalDir); err != nil {
		return model.InstalledPlugin{}, fmt.Errorf("替换插件目录失败：%w", err)
	}
	cleanupTmp = false

	// 更新安装时间戳
	now := time.Now().UnixMilli()
	m.mu.Lock()
	rec, exists := m.state[manifest.ID]
	if !exists {
		rec = pluginStateRecord{
			Enabled:     true,
			InstalledAt: now,
			UpdatedAt:   now,
			SourceRepo:  sourceRepo,
		}
	} else {
		rec.UpdatedAt = now
		if sourceRepo != "" {
			rec.SourceRepo = sourceRepo
		}
	}
	m.state[manifest.ID] = rec
	m.saveStateLocked()
	m.mu.Unlock()

	if err := m.loadOne(finalDir, sourceRepo); err != nil {
		return model.InstalledPlugin{}, err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()
	lp := m.plugins[manifest.ID]
	if lp == nil {
		return model.InstalledPlugin{}, errors.New("插件安装后加载失败")
	}
	return lp.info, nil
}

// FetchStoreCatalog 从指定插件源 URL 拉取 plugins.json，并合并本地已安装状态与版本更新标记。
func (m *Manager) FetchStoreCatalog(ctx context.Context, sourceURL string) (model.PluginStoreCatalog, error) {
	targetURL := strings.TrimSpace(sourceURL)
	if targetURL == "" {
		targetURL = DefaultStoreURL
	}
	client := netproxy.SharedHTTPClient(false, 20*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return model.PluginStoreCatalog{}, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Pragma", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return model.PluginStoreCatalog{}, fmt.Errorf("拉取插件源失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return model.PluginStoreCatalog{}, fmt.Errorf("插件源返回异常状态码：HTTP %d", resp.StatusCode)
	}

	var raw struct {
		Tags    []string                 `json:"tags"`
		Plugins []model.PluginStoreEntry `json:"plugins"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); err != nil {
		return model.PluginStoreCatalog{}, fmt.Errorf("解析插件源索引失败：%w", err)
	}

	return m.RefreshCatalogStatus(model.PluginStoreCatalog{
		SourceURL: targetURL,
		Tags:      raw.Tags,
		Plugins:   raw.Plugins,
	}), nil
}

// RefreshCatalogStatus matches a cached catalogue against the current local installations and app version.
func (m *Manager) RefreshCatalogStatus(catalog model.PluginStoreCatalog) model.PluginStoreCatalog {
	m.mu.RLock()
	installed := make(map[string]string, len(m.plugins))
	for id, lp := range m.plugins {
		installed[id] = lp.info.Manifest.Version
	}
	m.mu.RUnlock()

	catalog.AppVersion = m.appVersion
	for i := range catalog.Plugins {
		entry := &catalog.Plugins[i]
		version, ok := installed[entry.ID]
		entry.Compatible = IsCompatible(m.appVersion, entry.MinVersion)
		entry.Installed = ok
		entry.InstalledVersion = version
		entry.HasUpdate = ok && CompareVersion(entry.Version, version) > 0
	}
	return catalog
}

// InstallFromStore 从插件源查找指定插件并从 GitHub Release 下载 .akpkg 安装或升级。
func (m *Manager) InstallFromStore(ctx context.Context, sourceURL, pluginID string) (model.InstalledPlugin, error) {
	catalog, err := m.FetchStoreCatalog(ctx, sourceURL)
	if err != nil {
		return model.InstalledPlugin{}, err
	}
	var entry *model.PluginStoreEntry
	for i := range catalog.Plugins {
		if catalog.Plugins[i].ID == pluginID {
			entry = &catalog.Plugins[i]
			break
		}
	}
	if entry == nil {
		return model.InstalledPlugin{}, fmt.Errorf("插件商店中未找到插件：%s", pluginID)
	}
	if !entry.Compatible {
		return model.InstalledPlugin{}, fmt.Errorf("该插件需要 AniKino %s 或更高版本（当前 %s）", entry.MinVersion, m.appVersion)
	}

	owner := strings.TrimSpace(entry.Owner)
	repo := strings.TrimSpace(entry.Repo)
	filename := strings.TrimSpace(entry.Filename)
	verTag := "v" + strings.TrimPrefix(strings.TrimSpace(entry.Version), "v")

	// 优先按精确版本 tag 下载，彻底规避下载代理/CDN 缓存 releases/latest/download 旧包的问题；
	// 若仓库采用聚合 latest Release（单插件版本无独立 tag）返回 404，则带防缓存参数回退到 latest。
	candidates := []string{
		fmt.Sprintf("https://github.com/%s/%s/releases/download/%s/%s", owner, repo, verTag, filename),
		fmt.Sprintf("https://github.com/%s/%s/releases/latest/download/%s?v=%s&t=%d", owner, repo, filename, verTag, time.Now().Unix()),
	}

	// 保留 GitHub 下载地址，由共享 HTTP 客户端应用全局网络代理。
	client := netproxy.SharedHTTPClient(false, 90*time.Second)
	var (
		resp    *http.Response
		lastErr error
	)
	for _, dlURL := range candidates {
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
		if rErr != nil {
			lastErr = rErr
			continue
		}
		req.Header.Set("User-Agent", model.UserAgent())
		req.Header.Set("Cache-Control", "no-cache")
		req.Header.Set("Pragma", "no-cache")

		r, dErr := client.Do(req)
		if dErr != nil {
			lastErr = fmt.Errorf("下载插件包失败：%w", dErr)
			continue
		}
		if r.StatusCode == http.StatusNotFound {
			_ = r.Body.Close()
			lastErr = fmt.Errorf("下载插件包失败：HTTP 404（%s）", dlURL)
			continue
		}
		if r.StatusCode >= 400 {
			_ = r.Body.Close()
			return model.InstalledPlugin{}, fmt.Errorf("下载插件包失败：HTTP %d（%s）", r.StatusCode, dlURL)
		}
		resp = r
		break
	}
	if resp == nil {
		if lastErr != nil {
			return model.InstalledPlugin{}, lastErr
		}
		return model.InstalledPlugin{}, errors.New("下载插件包失败")
	}
	defer resp.Body.Close()

	tmpFile, err := os.CreateTemp(m.dir, "_dl_*.akpkg")
	if err != nil {
		return model.InstalledPlugin{}, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := io.Copy(tmpFile, io.LimitReader(resp.Body, maxPackageBytes)); err != nil {
		_ = tmpFile.Close()
		return model.InstalledPlugin{}, fmt.Errorf("保存插件包失败：%w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return model.InstalledPlugin{}, err
	}

	repoKey := fmt.Sprintf("%s/%s", entry.Owner, entry.Repo)
	return m.InstallPackageFile(tmpPath, repoKey)
}

// InstallFromURL 从指定 http/https 链接下载 .akpkg（或 .zip）插件包并安全安装或升级。
func (m *Manager) InstallFromURL(ctx context.Context, rawURL string) (model.InstalledPlugin, error) {
	trimmed := strings.TrimSpace(rawURL)
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return model.InstalledPlugin{}, errors.New("插件链接仅支持有效的 http/https 地址")
	}

	// 直链保留原始地址，和商店下载共用网络代理规则。
	client := netproxy.SharedHTTPClient(false, 90*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, trimmed, nil)
	if err != nil {
		return model.InstalledPlugin{}, fmt.Errorf("构造插件下载请求失败：%w", err)
	}
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Pragma", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return model.InstalledPlugin{}, fmt.Errorf("下载插件包失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return model.InstalledPlugin{}, fmt.Errorf("下载插件包失败：HTTP %d", resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp(m.dir, "_dl_url_*.akpkg")
	if err != nil {
		return model.InstalledPlugin{}, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := io.Copy(tmpFile, io.LimitReader(resp.Body, maxPackageBytes)); err != nil {
		_ = tmpFile.Close()
		return model.InstalledPlugin{}, fmt.Errorf("保存插件包失败：%w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return model.InstalledPlugin{}, err
	}

	return m.InstallPackageFile(tmpPath, "")
}

func (m *Manager) loadState() {
	raw, err := os.ReadFile(m.statePath)
	if err != nil {
		return
	}
	var sf pluginStateFile
	if json.Unmarshal(raw, &sf) == nil && sf.Plugins != nil {
		m.state = sf.Plugins
	}
}

func (m *Manager) saveStateLocked() {
	b, err := json.MarshalIndent(pluginStateFile{Plugins: m.state}, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(m.statePath, b, 0o600)
}

func readManifestFile(path string) (model.PluginManifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return model.PluginManifest{}, err
	}
	return parseManifestBytes(raw)
}

func parseManifestBytes(raw []byte) (model.PluginManifest, error) {
	var mf model.PluginManifest
	if err := json.Unmarshal(raw, &mf); err != nil {
		return model.PluginManifest{}, fmt.Errorf("解析 plugin.json 失败：%w", err)
	}
	mf.ID = strings.TrimSpace(mf.ID)
	mf.Name = strings.TrimSpace(mf.Name)
	mf.Version = strings.TrimSpace(mf.Version)
	mf.Type = strings.ToLower(strings.TrimSpace(mf.Type))
	if mf.ID == "" || strings.ContainsAny(mf.ID, `/\ `) || strings.Contains(mf.ID, "..") {
		return model.PluginManifest{}, fmt.Errorf("非法的插件 ID：%q", mf.ID)
	}
	if mf.Name == "" {
		return model.PluginManifest{}, errors.New("plugin.json 缺少 name 字段")
	}
	if mf.Version == "" {
		return model.PluginManifest{}, errors.New("plugin.json 缺少 version 字段")
	}
	if mf.Type == "" {
		return model.PluginManifest{}, errors.New("plugin.json 缺少 type 字段")
	}
	return mf, nil
}

// readZipIconDataURL 从 .akpkg 压缩包内读取插件图标并编码为 data URL（上限 256 KB）。
func readZipIconDataURL(files []*zip.File, iconRel string) string {
	candidates := make([]string, 0, 3)
	if cleaned := filepath.ToSlash(strings.TrimPrefix(filepath.Clean(strings.TrimSpace(iconRel)), "./")); cleaned != "" && cleaned != "." && !strings.HasPrefix(cleaned, "..") {
		candidates = append(candidates, cleaned)
	}
	candidates = append(candidates, "icon.svg", "icon.png")

	for _, want := range candidates {
		for _, f := range files {
			if f.FileInfo().IsDir() {
				continue
			}
			name := filepath.ToSlash(strings.TrimPrefix(filepath.Clean(f.Name), "./"))
			if !strings.EqualFold(name, want) {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				continue
			}
			raw, readErr := io.ReadAll(io.LimitReader(rc, (256<<10)+1))
			_ = rc.Close()
			if readErr != nil || len(raw) == 0 || len(raw) > 256<<10 {
				continue
			}
			mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
			if mt == "" {
				if strings.HasSuffix(strings.ToLower(name), ".svg") {
					mt = "image/svg+xml"
				} else {
					mt = "image/png"
				}
			}
			return "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(raw)
		}
	}
	return ""
}

func readIconDataURL(pluginDir, iconRel string) string {
	iconRel = strings.TrimSpace(iconRel)
	if iconRel == "" {
		for _, candidate := range []string{"icon.svg", "icon.png"} {
			if _, err := os.Stat(filepath.Join(pluginDir, candidate)); err == nil {
				iconRel = candidate
				break
			}
		}
	}
	if iconRel == "" {
		return ""
	}
	full := filepath.Join(pluginDir, filepath.Clean(iconRel))
	rel, err := filepath.Rel(pluginDir, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	raw, err := os.ReadFile(full)
	if err != nil || len(raw) == 0 || len(raw) > 256<<10 {
		return ""
	}
	mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(full)))
	if mt == "" {
		if strings.HasSuffix(strings.ToLower(full), ".svg") {
			mt = "image/svg+xml"
		} else {
			mt = "image/png"
		}
	}
	return fmt.Sprintf("data:%s;base64,%s", mt, base64.StdEncoding.EncodeToString(raw))
}

func readThemeCSS(pluginDir, styleRel string) (string, error) {
	styleRel = strings.TrimSpace(styleRel)
	if styleRel == "" {
		styleRel = "theme.css"
	}
	full := filepath.Join(pluginDir, filepath.Clean(styleRel))
	rel, err := filepath.Rel(pluginDir, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("非法的主题样式路径：%s", styleRel)
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("主题插件缺少样式文件：%s", styleRel)
	}
	if info.Size() > 256<<10 {
		return "", fmt.Errorf("主题样式文件过大（上限 256 KB）")
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return "", fmt.Errorf("读取主题样式失败：%w", err)
	}
	return string(raw), nil
}
