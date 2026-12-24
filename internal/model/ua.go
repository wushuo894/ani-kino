package model

import (
	"fmt"
	"runtime"
)

const (
	// AppName 应用标识名称。
	AppName = "AniKino"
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
