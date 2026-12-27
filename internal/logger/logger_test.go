package logger

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRotatingWriter 验证旧日志限长、运行中轮转及超长单条消息的边界。
func TestRotatingWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.log")
	if err := os.WriteFile(path, []byte("old-12345678"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := openRotatingWriter(path, 8)
	if err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		t.Helper()
		if n, err := w.Write([]byte(s)); err != nil || n != len(s) {
			t.Fatalf("write %q: n=%d err=%v", s, n, err)
		}
	}
	assertFile := func(name, want string) {
		t.Helper()
		got, err := os.ReadFile(name)
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, want %q (err=%v)", name, got, want, err)
		}
	}
	backup := path + "." + dayOf(time.Now()).Format(logDateLayout)
	write("abc")
	assertFile(backup, "12345678")
	write("defgh")
	assertFile(path, "abcdefgh")
	write("long-98765432")
	assertFile(path, "98765432")
	assertFile(backup, "abcdefgh")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestLogHistoryRetention 验证跨日轮转和七天后的备份过期。
func TestLogHistoryRetention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mpv.log")
	w, err := openRotatingWriter(path, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	now := time.Date(2026, 12, 21, 13, 0, 0, 0, time.UTC)
	w.now = func() time.Time { return now }
	if _, err := w.Write([]byte("previous day")); err != nil {
		t.Fatal(err)
	}
	now = now.AddDate(0, 0, 1)
	if _, err := w.Write([]byte("current day")); err != nil {
		t.Fatal(err)
	}
	backup := path + ".2026-12-21"
	if data, err := os.ReadFile(backup); err != nil || string(data) != "previous day" {
		t.Fatalf("跨日备份内容 %q，err=%v", data, err)
	}
	if err := cleanLogHistory(path, now.AddDate(0, 0, 5)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatal("七天窗口内的备份被删除", err)
	}
	if err := cleanLogHistory(path, now.AddDate(0, 0, 6)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("过期备份未删除", err)
	}
}
