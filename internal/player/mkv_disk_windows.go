//go:build windows

package player

// queryDiskFreeBytes 在非 macOS 平台上无需启用 AVPlayer HLS 卷余量检测，返回 0 使用默认配额。
func queryDiskFreeBytes(_ string) int64 {
	return 0
}
