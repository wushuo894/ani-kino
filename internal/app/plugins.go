package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/plugin"
)

// ListInstalledPlugins 返回所有已安装的插件列表与运行状态。
func (a *App) ListInstalledPlugins() []model.InstalledPlugin {
	if a.plugins == nil {
		return []model.InstalledPlugin{}
	}
	return a.plugins.ListInstalled()
}

// ListPluginSources 返回所有已启用且加载成功的媒体源插件元信息（供前端添加源弹窗动态渲染）。
func (a *App) ListPluginSources() []model.PluginSourceMeta {
	if a.plugins == nil {
		return []model.PluginSourceMeta{}
	}
	return a.plugins.ListEnabledSourceMetas()
}

// GetActivePluginTheme 返回当前生效的主题插件 CSS（未启用任何主题插件时返回 nil）。
func (a *App) GetActivePluginTheme() *model.ActiveThemePlugin {
	if a.plugins == nil {
		return nil
	}
	return a.plugins.GetActiveTheme()
}

// FetchPluginStore 从官方插件源拉取插件商店列表，并标注本地已安装与更新状态。
func (a *App) FetchPluginStore() (model.PluginStoreCatalog, error) {
	if a.plugins == nil {
		return model.PluginStoreCatalog{}, errors.New("插件管理器未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return a.plugins.FetchStoreCatalog(ctx, plugin.DefaultStoreURL)
}

// RefreshPluginStoreStatus updates local versions and compatibility without contacting the store.
func (a *App) RefreshPluginStoreStatus(catalog model.PluginStoreCatalog) (model.PluginStoreCatalog, error) {
	if a.plugins == nil {
		return model.PluginStoreCatalog{}, errors.New("插件管理器未初始化")
	}
	return a.plugins.RefreshCatalogStatus(catalog), nil
}

// InstallPluginFromStore 从官方插件商店一键下载并安装/升级指定插件。
func (a *App) InstallPluginFromStore(pluginID string) (model.InstalledPlugin, error) {
	if a.plugins == nil {
		return model.InstalledPlugin{}, errors.New("插件管理器未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	info, err := a.plugins.InstallFromStore(ctx, plugin.DefaultStoreURL, pluginID)
	if err == nil {
		a.invalidatePlayDetailCache("", "")
		a.invalidateSourceAdminCache("")
	}
	return info, err
}

// InstallPluginFromURL 从外部 http/https 链接下载并安装 .akpkg 插件包（供 anikino://plugin/install?url=... 调用）。
func (a *App) InstallPluginFromURL(rawURL string) (model.InstalledPlugin, error) {
	if a.plugins == nil {
		return model.InstalledPlugin{}, errors.New("插件管理器未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	info, err := a.plugins.InstallFromURL(ctx, rawURL)
	if err == nil {
		a.invalidatePlayDetailCache("", "")
		a.invalidateSourceAdminCache("")
	}
	return info, err
}

// InstallPluginPackage 打开系统文件选择框导入本地 .akpkg（或 .zip）插件包。
func (a *App) InstallPluginPackage() (model.InstalledPlugin, error) {
	if a.plugins == nil {
		return model.InstalledPlugin{}, errors.New("插件管理器未初始化")
	}
	entries, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: "选择 AniKino 插件包 (.akpkg)",
		Filters: []mygo.FileFilter{
			{Name: "AniKino 插件包 (*.akpkg, *.zip)", Extensions: []string{"akpkg", "zip"}},
		},
	})
	if err != nil || len(entries) == 0 {
		return model.InstalledPlugin{}, err
	}
	info, err := a.plugins.InstallPackageFile(entries[0], "")
	if err == nil {
		a.invalidatePlayDetailCache("", "")
		a.invalidateSourceAdminCache("")
	}
	return info, err
}

// InspectLocalPluginPackage 只读解析经系统文件关联或拖入的本地 .akpkg 插件包元信息（用于安装确认弹窗展示）。
func (a *App) InspectLocalPluginPackage(filePath string) (model.PluginPackagePreview, error) {
	if a.plugins == nil {
		return model.PluginPackagePreview{}, errors.New("插件管理器未初始化")
	}
	clean := strings.TrimSpace(filePath)
	if clean == "" || !filepath.IsAbs(clean) || !strings.EqualFold(filepath.Ext(clean), ".akpkg") {
		return model.PluginPackagePreview{}, errors.New("无效的本地 .akpkg 插件包路径")
	}
	return a.plugins.InspectPackageFile(clean)
}

// InstallLocalPluginPackage 安装经系统文件关联或拖入的本地 .akpkg 插件包（由前端二次确认后调用）。
func (a *App) InstallLocalPluginPackage(filePath string) (model.InstalledPlugin, error) {
	if a.plugins == nil {
		return model.InstalledPlugin{}, errors.New("插件管理器未初始化")
	}
	clean := strings.TrimSpace(filePath)
	if clean == "" || !filepath.IsAbs(clean) || !strings.EqualFold(filepath.Ext(clean), ".akpkg") {
		return model.InstalledPlugin{}, errors.New("无效的本地 .akpkg 插件包路径")
	}
	info, err := a.plugins.InstallPackageFile(clean, "")
	if err == nil {
		a.invalidatePlayDetailCache("", "")
		a.invalidateSourceAdminCache("")
	}
	return info, err
}

// SetPluginEnabled 启用或禁用指定插件，媒体源插件立即热生效。
func (a *App) SetPluginEnabled(pluginID string, enabled bool) (model.InstalledPlugin, error) {
	if a.plugins == nil {
		return model.InstalledPlugin{}, errors.New("插件管理器未初始化")
	}
	info, err := a.plugins.SetEnabled(pluginID, enabled)
	if err == nil {
		a.invalidatePlayDetailCache("", "")
		a.invalidateSourceAdminCache("")
	}
	return info, err
}

// ReloadPlugin 热重载指定插件（重新读取脚本与配置）。
func (a *App) ReloadPlugin(pluginID string) (model.InstalledPlugin, error) {
	if a.plugins == nil {
		return model.InstalledPlugin{}, errors.New("插件管理器未初始化")
	}
	info, err := a.plugins.Reload(pluginID)
	if err == nil {
		a.invalidatePlayDetailCache("", "")
		a.invalidateSourceAdminCache("")
	}
	return info, err
}

// UninstallPlugin 卸载指定插件并清理目录。
func (a *App) UninstallPlugin(pluginID string) error {
	if a.plugins == nil {
		return errors.New("插件管理器未初始化")
	}
	err := a.plugins.Uninstall(pluginID)
	if err == nil {
		a.invalidatePlayDetailCache("", "")
		a.invalidateSourceAdminCache("")
	}
	return err
}

// OpenPluginsDirectory 在系统文件管理器中打开插件安装目录。
func (a *App) OpenPluginsDirectory() error {
	if err := os.MkdirAll(a.paths.PluginsDir, 0o700); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(a.paths.PluginsDir)
}

// GetPluginConfig 读取指定插件的参数配置（自动补齐 plugin.json 声明的默认值）。
func (a *App) GetPluginConfig(pluginID string) (map[string]string, error) {
	if a.plugins == nil {
		return nil, errors.New("插件管理器未初始化")
	}
	return a.plugins.GetPluginConfig(pluginID)
}

// SavePluginConfig 保存指定插件的参数配置并立即生效。
func (a *App) SavePluginConfig(pluginID string, values map[string]string) error {
	if a.plugins == nil {
		return errors.New("插件管理器未初始化")
	}
	return a.plugins.SavePluginConfig(pluginID, values)
}
