//go:build darwin

package app

import "testing"

func TestDarwinDefaultAppPathForExtension(t *testing.T) {
	if err := initDarwinFileAssoc(); err != nil {
		t.Fatalf("initDarwinFileAssoc 失败: %v", err)
	}
	if got := darwinDefaultAppPathForExtension("mp4"); got == "" {
		t.Fatalf("期望 mp4 返回系统默认应用路径，实际为空")
	}
	// 动态 UTI（如 .akpkg）在已安装 AniKino.app 时也应能正常返回路径，不应崩溃或报错。
	_ = darwinDefaultAppPathForExtension("akpkg")
}
