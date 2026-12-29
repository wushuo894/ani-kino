package app

import (
	"slices"
	"testing"
)

func TestCollectGroupExtensions(t *testing.T) {
	// 默认分组应包含 MP4、MKV 与插件包，不包含其他视频扩展名与蓝光 ISO。
	defExts := collectGroupExtensions(nil)
	if !slices.Contains(defExts, "mp4") || !slices.Contains(defExts, "mkv") || !slices.Contains(defExts, "akpkg") {
		t.Fatalf("默认关联扩展名缺失关键项: %v", defExts)
	}
	if len(defExts) != 3 {
		t.Fatalf("默认关联应仅包含 mp4/mkv/akpkg，实际: %v", defExts)
	}
	if slices.Contains(defExts, "iso") || slices.Contains(defExts, "mov") {
		t.Fatalf("默认关联不应包含 iso 或 mov: %v", defExts)
	}

	// 显式选择蓝光分组时应仅返回 iso。
	isoOnly := collectGroupExtensions([]string{"bluray"})
	if len(isoOnly) != 1 || isoOnly[0] != "iso" {
		t.Fatalf("仅选 bluray 分组结果异常: %v", isoOnly)
	}
}

func TestGetPlatformFileAssociationStatus(t *testing.T) {
	st := getPlatformFileAssociationStatus()
	if len(st.Groups) != 4 {
		t.Fatalf("期望返回 4 个文件关联分组，实际 %d", len(st.Groups))
	}
}
