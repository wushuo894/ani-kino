package player

import (
	"os"
	"path/filepath"

	"github.com/wushuo894/ani-kino/internal/model"
)

// BuiltinPresets 返回内置的 4 档画质与超分预设。
func BuiltinPresets() []model.PlayerPreset {
	return []model.PlayerPreset{
		{
			ID:          "original",
			Name:        "原画直出",
			Description: "最低功耗，关闭额外着色器，保持片源原始观感。",
			Shaders:     []string{},
			Deband:      false,
			HDRMode:     "auto",
		},
		{
			ID:          "enhance",
			Name:        "轻度增强",
			Description: "开启去色带（deband）与高质量缩放，修复暗部断层并提升清晰度。",
			Shaders:     []string{},
			Deband:      true,
			HDRMode:     "auto",
		},
		{
			ID:          "anime4k",
			Name:        "动漫超分",
			Description: "启用 Anime4K GLSL 超分管线 + 去色带，显著锐化线条与细节。",
			Shaders: []string{
				"Anime4K_Clamp_Highlights.glsl",
				"Anime4K_Restore_CNN_M.glsl",
				"Anime4K_Upscale_CNN_x2_M.glsl",
				"Anime4K_AutoDownscalePre_x2.glsl",
				"Anime4K_Upscale_CNN_x2_S.glsl",
			},
			Deband:  true,
			HDRMode: "auto",
		},
		{
			ID:          "hdr",
			Name:        "影视 HDR 优化",
			Description: "启用 libplacebo HDR/杜比视界色彩直通与动态色调映射（spline）。",
			Shaders:     []string{},
			Deband:      true,
			HDRMode:     "hdr-vivid",
		},
	}
}

// ResolvePreset 按 ID 查找画质预设，未命中时回退到原画直出。
func ResolvePreset(id string) model.PlayerPreset {
	presets := BuiltinPresets()
	for _, p := range presets {
		if p.ID == id {
			return p
		}
	}
	return presets[0]
}

// ResolveAnime4KShaders 按独立超分模式（off / fast / hq）解析磁盘上存在的 Anime4K GLSL 管线路径。
func ResolveAnime4KShaders(shaderDir, mode string) []string {
	var names []string
	switch mode {
	case "fast":
		names = []string{
			"Anime4K_Clamp_Highlights.glsl",
			"Anime4K_Restore_CNN_M.glsl",
			"Anime4K_Upscale_CNN_x2_M.glsl",
			"Anime4K_AutoDownscalePre_x2.glsl",
			"Anime4K_AutoDownscalePre_x4.glsl",
			"Anime4K_Upscale_CNN_x2_S.glsl",
		}
	case "hq":
		names = []string{
			"Anime4K_Clamp_Highlights.glsl",
			"Anime4K_Restore_CNN_VL.glsl",
			"Anime4K_Upscale_CNN_x2_VL.glsl",
			"Anime4K_AutoDownscalePre_x2.glsl",
			"Anime4K_AutoDownscalePre_x4.glsl",
			"Anime4K_Upscale_CNN_x2_M.glsl",
		}
	default:
		return nil
	}
	paths := make([]string, 0, len(names))
	for _, name := range names {
		full := filepath.Join(shaderDir, name)
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			paths = append(paths, full)
		}
	}
	return paths
}

// ResolveShaderPaths 根据预设返回当前磁盘上实际存在的着色器绝对路径列表。
func ResolveShaderPaths(shaderDir string, preset model.PlayerPreset) []string {
	paths := make([]string, 0, len(preset.Shaders))
	for _, name := range preset.Shaders {
		full := filepath.Join(shaderDir, name)
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			paths = append(paths, full)
		}
	}
	return paths
}

// CountInstalledShaders 统计着色器目录中已安装的 .glsl 文件数。
func CountInstalledShaders(shaderDir string) int {
	entries, err := os.ReadDir(shaderDir)
	if err != nil {
		return 0
	}
	count := 0
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".glsl" {
			count++
		}
	}
	return count
}
