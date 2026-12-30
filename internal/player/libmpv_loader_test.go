package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestInvalidLibmpvDoesNotPanic 覆盖存在且能加载、但缺少 MPV 导出的动态库。
func TestInvalidLibmpvDoesNotPanic(t *testing.T) {
	if runtime.GOOS == "windows" {
		checkInvalidLibmpv(t, filepath.Join(os.Getenv("SystemRoot"), "System32", "kernel32.dll"), "mpv_client_api_version")
		return
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("未安装 C 编译器，无法生成测试动态库")
	}
	for _, tc := range []struct {
		name, source, missing string
	}{
		{"unrelated", "void unrelated(void) {}", "mpv_client_api_version"},
		{"incomplete", "unsigned long mpv_client_api_version(void) { return 0; }", "mpv_create"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "fixture.c")
			path := filepath.Join(dir, "fixture.so")
			flag := "-shared"
			if runtime.GOOS == "darwin" {
				flag = "-dynamiclib"
				path = filepath.Join(dir, "fixture.dylib")
			}
			if err := os.WriteFile(src, []byte(tc.source), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(cc, flag, "-fPIC", "-o", path, src).CombinedOutput(); err != nil {
				t.Fatalf("构建测试库失败：%v %s", err, out)
			}
			checkInvalidLibmpv(t, path, tc.missing)
		})
	}
}

// checkInvalidLibmpv 同时验证设置校验、旧配置预加载与实际加载返回错误。
func checkInvalidLibmpv(t *testing.T, path, missing string) {
	t.Helper()
	h, err := openSharedLib(path)
	if err != nil {
		t.Fatalf("测试库应可被系统加载：%v", err)
	}
	closeSharedLib(h)
	if err := ValidateLibmpvPath(path); err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("路径校验应报告缺少 %s，实际：%v", missing, err)
	}
	m := &Manager{runtimeDir: t.TempDir()}
	m.Preload(path)
	api, err := m.ensureLoaded(path)
	if err == nil || !strings.Contains(err.Error(), missing) || api != nil || m.api != nil {
		t.Fatalf("加载失败后不应留下 API：api=%v，err=%v", api, err)
	}
	if err := ValidateLibmpvPath(""); err != nil {
		t.Fatalf("应允许清空自定义路径：%v", err)
	}
}
