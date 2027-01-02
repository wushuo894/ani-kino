//go:build !darwin

package player

// 其他平台继续由各自的 mpv 视频输出管理显示动态范围。
func updateEDROutput(_ *embeddedSurface, _, _ bool, _ func(string, string) bool) {}
func hdrOutputConfigured(_ *embeddedSurface) bool                                { return false }

// mpvDisplayOutput 在 Windows 和 Linux 上读取视频输出驱动报告的渲染目标。
func mpvDisplayOutput(_ *embeddedSurface, api *libmpvAPI, ctx uintptr) (string, string) {
	return readMPVRenderTarget(api, ctx)
}
