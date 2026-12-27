package player

import (
	"runtime"
	"strings"
)

// joinShaderPaths 使用 libmpv 在当前平台上的路径列表分隔符。
func joinShaderPaths(paths []string) string {
	if runtime.GOOS == "windows" {
		return strings.Join(paths, ";")
	}
	return strings.Join(paths, ":")
}

// selectAnime4KShaders 保存用户选择，并更新已经起播的片源。
func (m *Manager) selectAnime4KShaders(paths []string) {
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.anime4kShaderList = joinShaderPaths(paths)
	m.applyAnime4KShadersLocked()
}

// refreshAnime4KShaders 按当前媒体世代重新判断，避免旧集事件修改新集。
func (m *Manager) refreshAnime4KShaders(ctx uintptr, generation uint64) {
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeCtx == ctx && m.activeLoadGen == generation {
		m.applyAnime4KShadersLocked()
	}
}

// applyAnime4KShadersLocked 按解码后的片源尺寸判断，调用方需持有 ctxMu 和 mu。
func (m *Manager) applyAnime4KShadersLocked() {
	if m.api == nil || m.activeCtx == 0 || !m.playing || m.readyLoadGen != m.activeLoadGen {
		return
	}
	var shaders string
	if m.anime4kShaderList != "" {
		width := readFloatProp(m.api, m.activeCtx, "width")
		height := readFloatProp(m.api, m.activeCtx, "height")
		// 3840 或 2160 的门槛兼顾裁去黑边的宽银幕片源和竖屏 4K。
		if width > 0 && height > 0 && max(width, height) < 3840 && min(width, height) < 2160 {
			shaders = m.anime4kShaderList
		}
	}
	if shaders != m.activeAnime4KShaders && m.api.setPropertyString(m.activeCtx, "glsl-shaders", shaders) >= 0 {
		m.activeAnime4KShaders = shaders
	}
}
