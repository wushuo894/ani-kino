//go:build !darwin && !linux && !windows

package macisland

// SetWindowHandle 在未实现系统媒体中心的平台上为空操作。
func SetWindowHandle(_ uintptr) {}

// InitNowPlaying 在未实现系统媒体中心的平台上为空操作。
func InitNowPlaying(_ RemoteHandlers) {}

// UpdateNowPlaying 在未实现系统媒体中心的平台上为空操作。
func UpdateNowPlaying(_ NowPlayingInfo) {}

// ClearNowPlaying 在未实现系统媒体中心的平台上为空操作。
func ClearNowPlaying() {}
