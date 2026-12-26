package model

import (
	"fmt"
	"runtime"
)

const (
	// AppName 应用标识名称。
	AppName = "AniKino"
	// DownloadClientName 下载通道独立客户端名称（供服务端与反代区分下载与在线播放）。
	DownloadClientName = "AniKino-Download"
	// AppVersion 当前客户端版本号。
	AppVersion = "0.1.0"
)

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
	return fmt.Sprintf("%s/%s (%s; %s)", AppName, AppVersion, PlatformLabel(), runtime.GOARCH)
}

// DownloadUserAgent 返回媒体下载专用 User-Agent 字符串，便于 Emby/反代/网盘按 UA 单独限速或分流控制。
func DownloadUserAgent() string {
	return fmt.Sprintf("%s/%s (%s; %s)", DownloadClientName, AppVersion, PlatformLabel(), runtime.GOARCH)
}
