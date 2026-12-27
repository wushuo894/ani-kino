package model

import (
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
)

const (
	// AppName 应用标识名称。
	AppName = "AniKino"
	// DownloadClientName 下载通道独立客户端名称（供服务端与反代区分下载与在线播放）。
	DownloadClientName = "AniKino-Download"
	// defaultDevVersion 未注入发行版本号（如纯单元测试）时的兜底标识。
	defaultDevVersion = "dev"
)

var appVersionStore atomic.Value

// SetAppVersion 在应用启动时同步 MyGo 注入的构建版本号（单一真源来自 mygo.json / 发行参数）。
func SetAppVersion(version string) {
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if v == "" {
		return
	}
	appVersionStore.Store(v)
}

// CurrentAppVersion 返回当前运行态应用版本号。
func CurrentAppVersion() string {
	if v, ok := appVersionStore.Load().(string); ok && v != "" {
		return v
	}
	return defaultDevVersion
}

// PlatformLabel 返回标准平台名称，用于 User-Agent 与 Emby/Jellyfin 设备标识。
func PlatformLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	default:
		return runtime.GOOS
	}
}

// UserAgent 返回全应用统一的 HTTP / libmpv User-Agent 字符串。
func UserAgent() string {
	return fmt.Sprintf("%s/%s (%s; %s)", AppName, CurrentAppVersion(), PlatformLabel(), runtime.GOARCH)
}

// DownloadUserAgent 返回媒体下载专用 User-Agent 字符串，便于 Emby/反代/网盘按 UA 单独限速或分流控制。
func DownloadUserAgent() string {
	return fmt.Sprintf("%s/%s (%s; %s)", DownloadClientName, CurrentAppVersion(), PlatformLabel(), runtime.GOARCH)
}
