//go:build !darwin

package player

// PrewarmAVPlayer 在其他平台沿用 libmpv 的启动预加载。
func PrewarmAVPlayer(_ bool) error { return nil }

// avPlayerEligibleForHDR 在其他平台不会启用原生 AVPlayer。
func avPlayerEligibleForHDR() bool { return false }

// openAVPlayer 在其他平台保留统一入口，由内核选择器继续使用 libmpv。
func openAVPlayer(_ PlayRequest) (nativePlayer, error) {
	return nil, errAVPlayerUnsupported
}

// canRenderASS 的原生字幕渲染仅用于 macOS AVPlayer。
func canRenderASS(_ string) bool { return false }

// AVMetalFXSupported 仅在支持 MetalFX 的 macOS 设备返回 true。
func AVMetalFXSupported() bool { return false }
