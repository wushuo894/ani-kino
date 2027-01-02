package player

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// TestRetryWindowsAssetRename 用虚拟时钟模拟 Windows 改名时的短暂占用、长时间占用和取消。
func TestRetryWindowsAssetRename(t *testing.T) {
	for _, tc := range []struct {
		name      string
		code      syscall.Errno
		failures  int
		wantCalls int
		wantErr   error
	}{
		{"access denied", 5, 1, 2, nil},
		{"sharing violation", 32, 2, 3, nil},
		{"lock violation", 33, 3, 4, nil},
		{"persistent denial", 5, 100, 8, syscall.Errno(5)},
		{"path not found", 3, 1, 1, syscall.Errno(3)},
		{"cancel during wait", 5, 1, 1, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if tc.wantErr == context.DeadlineExceeded {
					// 在首轮等待结束前取消，不能继续尝试安装。
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, 20*time.Millisecond)
					defer cancel()
				}
				start := time.Now()
				calls := 0
				err := retryWindowsAssetRename(ctx, func() error {
					calls++
					if calls <= tc.failures {
						return &os.LinkError{Op: "rename", Old: "stage", New: "ffmpeg", Err: tc.code}
					}
					return nil
				})
				if !errors.Is(err, tc.wantErr) || calls != tc.wantCalls || time.Since(start) > 2250*time.Millisecond {
					t.Fatalf("调用 %d 次，耗时 %v，错误 %v", calls, time.Since(start), err)
				}
			})
		})
	}
}

// TestPublishAssetCopy 验证备用安装完整保留两个程序，并清理临时目录。
func TestPublishAssetCopy(t *testing.T) {
	root := t.TempDir()
	stage, target := filepath.Join(root, ".ffmpeg-stage"), filepath.Join(root, "ffmpeg")
	if err := os.Mkdir(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	files := []string{"ffmpeg.exe", "ffprobe.exe"}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(stage, name), []byte(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := publishAssetCopy(t.Context(), stage, target); err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(target, name))
		if err != nil || string(data) != name {
			t.Fatalf("安装 %s 失败，内容 %q，错误 %v", name, data, err)
		}
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 || entries[0].Name() != "ffmpeg" {
		t.Fatalf("安装后仅应保留正式目录，得到 %v，错误 %v", entries, err)
	}
}

// TestSwapDirectoryAtomicPublishFailure 模拟旧目录已备份、准备安装的新目录却已丢失。
func TestSwapDirectoryAtomicPublishFailure(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "ffmpeg")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(target, "ffmpeg.exe")
	if err := os.WriteFile(old, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := swapDirectoryAtomic(t.Context(), filepath.Join(root, "missing"), target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("应返回源目录缺失错误，得到 %v", err)
	}
	if data, err := os.ReadFile(old); err != nil || string(data) != "old" {
		t.Fatalf("旧版本未恢复，内容 %q，错误 %v", data, err)
	}
}
