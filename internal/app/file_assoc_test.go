package app

import (
	"slices"
	"testing"
)

func TestCollectGroupExtensions(t *testing.T) {
	// 默认分组应包含视频和插件包，不包含蓝光 ISO。
	defExts := collectGroupExtensions(nil)
	if !slices.Contains(defExts, "mkv") || !slices.Contains(defExts, "mp4") || !slices.Contains(defExts, "akpkg") {
		t.Fatalf("默认关联扩展名缺失关键项: %v", defExts)
	}
	if slices.Contains(defExts, "iso") {
		t.Fatalf("默认关联不应包含 iso，避免误抢磁盘镜像挂载: %v", defExts)
	}

	// 显式选择蓝光分组时应仅返回 iso。
	isoOnly := collectGroupExtensions([]string{"bluray"})
	if len(isoOnly) != 1 || isoOnly[0] != "iso" {
		t.Fatalf("仅选 bluray 分组结果异常: %v", isoOnly)
	}
}

func TestGetPlatformFileAssociationStatus(t *testing.T) {
	st := getPlatformFileAssociationStatus()
	if len(st.Groups) != 3 {
		t.Fatalf("期望返回 3 个文件关联分组，实际 %d", len(st.Groups))
	}
}
