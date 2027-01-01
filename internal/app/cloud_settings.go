package app

import (
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store"
	"github.com/wushuo894/ani-kino/internal/webdavsync"
)

// applyThemeAndProxy 保留被明确编辑的主题与全局代理组。
func applyThemeAndProxy(dst *model.AppSettings, edited model.AppSettings, keepTheme, keepProxy bool) {
	if keepTheme {
		dst.Theme, dst.AccentColor = edited.Theme, edited.AccentColor
	}
	if keepProxy {
		dst.ProxyEnabled, dst.ProxyURL = edited.ProxyEnabled, edited.ProxyURL
		dst.ProxyNoProxy, dst.ProxyAllowLAN = edited.ProxyNoProxy, edited.ProxyAllowLAN
	}
}

// themeProxyChanges 只识别本次修复范围内的设置；播放器回源直连是设备本地设置。
func themeProxyChanges(before, after model.AppSettings) (theme, proxy bool) {
	return before.Theme != after.Theme || before.AccentColor != after.AccentColor,
		before.ProxyEnabled != after.ProxyEnabled || before.ProxyURL != after.ProxyURL ||
			before.ProxyNoProxy != after.ProxyNoProxy || before.ProxyAllowLAN != after.ProxyAllowLAN
}

// mergeCloudAppSettings 将远端设置与尚未上传的本机主题、全局代理编辑一起保存。
func (a *App) mergeCloudAppSettings(remote model.AppSettings, target string, localSourceIDs map[string]struct{}, themeProxyOnly bool) (model.AppSettings, error) {
	a.cloudSettingsMu.Lock()
	defer a.cloudSettingsMu.Unlock()
	local, err := a.store.GetSettings()
	if err != nil {
		return local, err
	}
	edits, err := a.store.CloudSettingsEdits(target)
	if err != nil {
		return local, err
	}
	merged := local
	if themeProxyOnly {
		applyThemeAndProxy(&merged, remote, remote.Theme != "" && edits.Theme == "", edits.Proxy == "")
	} else {
		merged = webdavsync.MergeDeviceLocalSettings(local, remote)
		merged = webdavsync.MergeDeviceLocalShelfSettings(merged, local, localSourceIDs)
		// 目录源不随同步包上传，其他设备回传的空首页不能清除本机有效的目录选择。
		if _, ok := localSourceIDs[local.DefaultHomeSourceID]; ok {
			merged.DefaultHomeSourceID = local.DefaultHomeSourceID
		}
		applyThemeAndProxy(&merged, local, edits.Theme != "", edits.Proxy != "")
	}
	return merged, a.store.SaveSettings(merged)
}

// pendingThemeProxyEdits 将主题和代理组的待上传标记与设置一同持久化。
func pendingThemeProxyEdits(before, after model.AppSettings) store.CloudSettingsEdits {
	var edits store.CloudSettingsEdits
	theme, proxy := themeProxyChanges(before, after)
	if theme {
		edits.Theme = newID()
	}
	if proxy {
		edits.Proxy = newID()
	}
	return edits
}
