package player

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

// Status 返回当前播放内核、FFmpeg、libass、着色器与下载状态快照。
func (m *Manager) Status(customPath string) model.PlayerRuntimeStatus {
	m.mu.Lock()
	defer m.mu.Unlock()

	libPath := m.discoverLibmpv(customPath)
	version := ""
	ready := libPath != ""
	if ready {
		if m.api != nil && m.api.libPath == libPath && m.api.clientAPIVersion != nil {
			v := m.api.clientAPIVersion()
			version = fmt.Sprintf("libmpv %d.%d", v>>16, v&0xffff)
		} else {
			version = "libmpv 内嵌内核"
		}
	}
	shaderCount := CountInstalledShaders(m.shaderDir)
	ffmpegPath := FindFFmpegBinary()
	ffprobePath := FindFFprobeBinary()
	ffmpegReady := ffmpegPath != "" && ffprobePath != ""
	bundledDir := filepath.Join(m.runtimeDir, "ffmpeg")
	ffmpegBundled := ffmpegPath != "" && strings.HasPrefix(filepath.Clean(ffmpegPath), filepath.Clean(bundledDir)+string(filepath.Separator))
	libassReady := AVPlayerAvailable() && canRenderASS(m.findSubtitleRenderer(customPath))

	return model.PlayerRuntimeStatus{
		AVPlayerAvailable:  AVPlayerAvailable(),
		AVMetalFXSupported: AVMetalFXSupported(),
		ActiveEngine:      m.activeEngineLocked(),
		LibmpvReady:       ready,
		LibmpvPath:        libPath,
		LibmpvVersion:     version,
		FFmpegReady:       ffmpegReady,
		FFmpegPath:        ffmpegPath,
		FFmpegBundled:     ffmpegBundled,
		LibassReady:       libassReady,
		ShadersReady:      shaderCount > 0,
		ShaderCount:       shaderCount,
		FontReady:         HasFallbackFont(m.fontDir),
		Downloading:       m.downloading,
		DownloadStage:     m.downloadStage,
		DownloadProgress:  m.downloadPct,
		DownloadError:     m.downloadErr,
		Playing:           m.playing,
		CurrentTitle:      m.currentTitle,
		CurrentPreset:     m.currentPreset,
	}
}

// DownloadAssets 一键下载应用内置同进程 libmpv 动态库、FFmpeg 媒体组件、Anime4K 超分着色器包与思源黑体兜底字体。
func (m *Manager) DownloadAssets() error {
	return m.startAssetDownload(true, true)
}

// DownloadAVPlayerAssets 专为 AVPlayer 模式一键补齐 FFmpeg/ffprobe 媒体组件与思源黑体兜底字体。
func (m *Manager) DownloadAVPlayerAssets() error {
	return m.startAssetDownload(false, false)
}

// DownloadAVLibass 专为 AVPlayer 模式补齐含 libass 的 ASS 字幕渲染库、FFmpeg 与兜底字体，跳过用不到的 Anime4K 着色器。
func (m *Manager) DownloadAVLibass() error {
	return m.startAssetDownload(true, false)
}

func (m *Manager) startAssetDownload(includeMPV, includeShaders bool) error {
	m.mu.Lock()
	if m.downloading {
		m.mu.Unlock()
		return errors.New("已有下载任务正在进行")
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.downloading = true
	m.downloadStage = "正在准备下载..."
	m.downloadPct = 0
	m.downloadErr = ""
	m.cancelDL = cancel
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			m.downloading = false
			m.cancelDL = nil
			m.mu.Unlock()
		}()

		needMPV := includeMPV && (m.discoverLibmpv("") == "" || (!includeShaders && AVPlayerAvailable() && !canRenderASS(m.findSubtitleRenderer(""))))
		if needMPV {
			if err := DownloadMPVRuntime(ctx, m.runtimeDir, func(stage string, pct int) {
				m.mu.Lock()
				m.downloadStage = stage
				m.downloadPct = pct * 45 / 100
				m.mu.Unlock()
			}); err != nil {
				m.mu.Lock()
				m.downloadErr = err.Error()
				m.mu.Unlock()
				return
			}
			if m.discoverLibmpv("") == "" {
				m.mu.Lock()
				m.downloadErr = "安装完成后仍未检测到运行库，请确认平台架构匹配或在设置中手动导入"
				m.mu.Unlock()
				return
			}
		}

		if FindFFmpegBinary() == "" || FindFFprobeBinary() == "" {
			basePct, spanPct := 45, 25
			if !includeMPV {
				basePct, spanPct = 5, 75
			} else if !includeShaders {
				basePct, spanPct = 45, 35
			}
			if err := DownloadFFmpeg(ctx, m.runtimeDir, func(stage string, pct int) {
				m.mu.Lock()
				m.downloadStage = stage
				m.downloadPct = basePct + pct*spanPct/100
				m.mu.Unlock()
			}); err != nil {
				m.mu.Lock()
				m.downloadErr = err.Error()
				m.mu.Unlock()
				return
			}
		}

		if includeShaders && CountInstalledShaders(m.shaderDir) == 0 {
			if _, err := DownloadShaders(ctx, m.shaderDir, func(stage string, pct int) {
				m.mu.Lock()
				m.downloadStage = stage
				m.downloadPct = 70 + pct*15/100
				m.mu.Unlock()
			}); err != nil {
				m.mu.Lock()
				m.downloadErr = err.Error()
				m.mu.Unlock()
				return
			}
		}

		if !HasFallbackFont(m.fontDir) {
			basePct, spanPct := 85, 15
			if !includeShaders {
				basePct, spanPct = 80, 20
			}
			if err := DownloadFallbackFont(ctx, m.fontDir, func(stage string, pct int) {
				m.mu.Lock()
				m.downloadStage = stage
				m.downloadPct = basePct + pct*spanPct/100
				m.mu.Unlock()
			}); err != nil {
				m.mu.Lock()
				m.downloadErr = err.Error()
				m.mu.Unlock()
				return
			}
		}

		m.mu.Lock()
		switch {
		case includeMPV && includeShaders:
			m.downloadStage = "libmpv 内核、FFmpeg、超分着色器与兜底字体已全部就绪"
		case includeMPV:
			m.downloadStage = "libass、FFmpeg 与兜底字体已全部就绪"
		default:
			m.downloadStage = "FFmpeg 媒体组件与兜底字体已全部就绪"
		}
		m.downloadPct = 100
		m.mu.Unlock()
	}()
	return nil
}

// CancelDownload 取消正在进行的下载任务。
func (m *Manager) CancelDownload() {
	m.mu.Lock()
	cancel := m.cancelDL
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// ClearDownloadedAssets 删除应用内置下载的 libmpv 动态库、内置 FFmpeg、超分着色器与兜底字体。
func (m *Manager) ClearDownloadedAssets() error {
	m.CancelDownload()
	if err := m.Stop(); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.downloading {
		return errors.New("正在下载中，请稍候再试")
	}

	for _, name := range []string{"libmpv", "ffmpeg", "mpv.app", "mpv", "mpv.exe", "mpv.tar.gz", "build-details.md", "anikino.lua"} {
		_ = os.RemoveAll(filepath.Join(m.runtimeDir, name))
	}
	if entries, err := os.ReadDir(m.shaderDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				_ = os.Remove(filepath.Join(m.shaderDir, e.Name()))
			}
		}
	}
	if entries, err := os.ReadDir(m.fontDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && isFontFileName(e.Name()) {
				_ = os.Remove(filepath.Join(m.fontDir, e.Name()))
			}
		}
	}

	m.downloadStage = ""
	m.downloadPct = 0
	m.downloadErr = ""
	return nil
}

// GetAssetGuide 返回当前平台的播放内核、FFmpeg、超分着色器与兜底字体手动下载指引。
func (m *Manager) GetAssetGuide() model.PlayerAssetGuide {
	return GetAssetGuide(m.runtimeDir)
}

// ImportLibmpv 导入用户手动下载的 libmpv 压缩包或动态库文件。
func (m *Manager) ImportLibmpv(filePath string) (string, error) {
	m.mu.Lock()
	if m.downloading {
		m.mu.Unlock()
		return "", errors.New("正在下载中，请稍候再试")
	}
	m.mu.Unlock()

	if err := ImportMPVRuntime(filePath, m.runtimeDir); err != nil {
		return "", err
	}
	libPath := m.discoverLibmpv("")
	if libPath == "" {
		return "", errors.New("导入完成但未在安装包中检测到适配当前平台的 libmpv 动态库，请核对文件架构与平台是否匹配")
	}
	return libPath, nil
}

// ImportShaders 导入用户手动下载的 Anime4K 压缩包或 GLSL 着色器文件。
func (m *Manager) ImportShaders(filePaths []string) (int, error) {
	return ImportShaders(filePaths, m.shaderDir)
}

// ImportFallbackFont 导入用户手动下载的兜底字幕字体文件。
func (m *Manager) ImportFallbackFont(filePath string) (string, error) {
	return ImportFallbackFont(filePath, m.fontDir)
}
