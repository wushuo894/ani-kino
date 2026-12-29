//go:build !darwin

package player

// openAVPlayer 在其他平台保留统一入口，由内核选择器继续使用 libmpv。
func openAVPlayer(_ PlayRequest) (nativePlayer, error) {
	return nil, errAVPlayerUnsupported
}

// canRenderASS 的原生字幕渲染仅用于 macOS AVPlayer。
func canRenderASS(_ string) bool { return false }
