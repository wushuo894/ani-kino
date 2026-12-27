package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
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

// FetchPluginStore 从插件源索引 URL 拉取插件商店列表，并标注本地已安装与更新状态。
func (a *App) FetchPluginStore(sourceURL string) (model.PluginStoreCatalog, error) {
	if a.plugins == nil {
		return model.PluginStoreCatalog{}, errors.New("插件管理器未初始化")
	}
	url := strings.TrimSpace(sourceURL)
	if url == "" {
		if cfg, err := a.store.GetSettings(); err == nil && strings.TrimSpace(cfg.PluginSourceURL) != "" {
			url = strings.TrimSpace(cfg.PluginSourceURL)
		} else {
			url = plugin.DefaultStoreURL
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return a.plugins.FetchStoreCatalog(ctx, url)
}

// InstallPluginFromStore 从插件商店一键下载并安装/升级指定插件。
func (a *App) InstallPluginFromStore(sourceURL, pluginID string) (model.InstalledPlugin, error) {
	if a.plugins == nil {
		return model.InstalledPlugin{}, errors.New("插件管理器未初始化")
	}
	url := strings.TrimSpace(sourceURL)
	downloadProxy := ""
	if cfg, err := a.store.GetSettings(); err == nil {
		if url == "" {
			url = strings.TrimSpace(cfg.PluginSourceURL)
		}
		downloadProxy = netproxy.EffectiveDownloadProxy(cfg)
	}
	if url == "" {
		url = plugin.DefaultStoreURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	info, err := a.plugins.InstallFromStore(ctx, url, pluginID, downloadProxy)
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
