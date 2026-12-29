package app

import (
	"errors"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

// defaultFileAssociationGroups 返回应用支持关联的文件格式分组（与 mygo.json 保持一致）。
func defaultFileAssociationGroups() []model.FileAssociationGroup {
	coreVideoExts := []string{"mp4", "mkv"}
	extraVideoExts := []string{
		"webm", "mov", "avi", "ts", "m2ts", "flv",
		"m4v", "wmv", "rmvb", "mpg", "mpeg", "ogv", "mk3d", "strm",
	}
	blurayExts := []string{"iso"}
	pluginExts := []string{"akpkg"}

	return []model.FileAssociationGroup{
		{
			ID:             "core_video",
			Name:           "常用视频（MP4 / MKV）",
			Description:    "MP4、MKV 主力番剧与影片格式",
			Extensions:     coreVideoExts,
			DefaultChecked: true,
			TotalCount:     len(coreVideoExts),
		},
		{
			ID:             "extra_video",
			Name:           "其他视频与流文件",
			Description:    "MOV、WEBM、AVI、TS、M2TS、FLV、M4V、WMV、RMVB、STRM 等 14 种格式",
			Extensions:     extraVideoExts,
			DefaultChecked: false,
			TotalCount:     len(extraVideoExts),
		},
		{
			ID:             "bluray",
			Name:           "蓝光光盘镜像（ISO）",
			Description:    "双击 .iso 直接用 AniKino 播放（按需勾选，避免影响系统镜像挂载）",
			Extensions:     blurayExts,
			DefaultChecked: false,
			TotalCount:     len(blurayExts),
		},
		{
			ID:             "plugin",
			Name:           "AniKino 插件包",
			Description:    "双击 .akpkg 文件直接导入并安装扩展插件",
			Extensions:     pluginExts,
			DefaultChecked: true,
			TotalCount:     len(pluginExts),
		},
	}
}

// collectGroupExtensions 根据前端勾选的分组 ID 提取去重后的扩展名列表。
func collectGroupExtensions(groupIDs []string) []string {
	want := make(map[string]bool, len(groupIDs))
	for _, id := range groupIDs {
		if trimmed := strings.TrimSpace(strings.ToLower(id)); trimmed != "" {
			want[trimmed] = true
		}
	}
	seen := make(map[string]bool)
	var exts []string
	for _, g := range defaultFileAssociationGroups() {
		if len(want) > 0 && !want[g.ID] {
			continue
		}
		if len(want) == 0 && !g.DefaultChecked {
			continue
		}
		for _, ext := range g.Extensions {
			if !seen[ext] {
				seen[ext] = true
				exts = append(exts, ext)
			}
		}
	}
	return exts
}

// GetFileAssociationStatus 返回当前平台文件默认打开方式的支持情况与各分组已接管数量。
func (a *App) GetFileAssociationStatus() model.FileAssociationStatus {
	return getPlatformFileAssociationStatus()
}

// ApplyFileAssociations 将选定分组的文件扩展名一键设为由 AniKino 默认打开（Windows 上跳转系统默认应用设置页）。
func (a *App) ApplyFileAssociations(groupIDs []string) (model.FileAssociationApplyResult, error) {
	status := getPlatformFileAssociationStatus()
	if status.OpenSettingsURL {
		return openPlatformDefaultAppsSettings()
	}
	if !status.Supported || !status.Available {
		hint := status.UnavailableHint
		if hint == "" {
			hint = "当前运行环境不支持一键设置默认打开方式"
		}
		return model.FileAssociationApplyResult{}, errors.New(hint)
	}
	exts := collectGroupExtensions(groupIDs)
	if len(exts) == 0 {
		return model.FileAssociationApplyResult{}, errors.New("请至少选择一个文件格式分组")
	}
	return applyPlatformFileAssociations(exts)
}
