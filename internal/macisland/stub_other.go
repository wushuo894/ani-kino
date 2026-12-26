//go:build !darwin

package macisland

// InitNowPlaying 在非 macOS 平台上为空操作。
func InitNowPlaying(_ RemoteHandlers) {}

// UpdateNowPlaying 在非 macOS 平台上为空操作。
func UpdateNowPlaying(_ NowPlayingInfo) {}

// ClearNowPlaying 在非 macOS 平台上为空操作。
func ClearNowPlaying() {}
