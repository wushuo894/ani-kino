//go:build !darwin

package player

// 其他平台继续由各自的 mpv 视频输出管理显示动态范围。
func updateEDROutput(_ *embeddedSurface, _, _ bool, _ func(string, string) bool) {}
func hdrOutputConfigured(_ *embeddedSurface) bool                                { return false }
func hdrOutputDisplayed(_ *embeddedSurface) bool                                 { return false }
