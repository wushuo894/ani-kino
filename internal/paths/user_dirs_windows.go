//go:build windows

package paths

import "golang.org/x/sys/windows"

// DesktopDir 返回当前用户的桌面，包含 OneDrive 或系统位置重定向。
func DesktopDir() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Desktop, windows.KF_FLAG_DONT_VERIFY)
}

// DownloadsDir 返回当前用户配置的下载目录。
func DownloadsDir() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_DONT_VERIFY)
}
