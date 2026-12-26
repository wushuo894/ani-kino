package downloader

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanupEmptyParentDirs(t *testing.T) {
	root := t.TempDir()

	// 1. 多层空目录应一直向上清理到 root 之下，但绝不删除 root 本身
	deepDir := filepath.Join(root, "Z", "葬送的芙莉莲 (2023)", "Season 01")
	if err := os.MkdirAll(deepDir, 0o755); err != nil {
		t.Fatalf("创建测试目录失败: %v", err)
	}
	// 放一个 .DS_Store 模拟 Finder 访问过的空目录
	if err := os.WriteFile(filepath.Join(deepDir, ".DS_Store"), []byte("x"), 0o644); err != nil {
		t.Fatalf("写入 .DS_Store 失败: %v", err)
	}

	cleanupEmptyParentDirs(deepDir, root)

	if _, err := os.Stat(filepath.Join(root, "Z")); !os.IsNotExist(err) {
		t.Fatalf("期望空祖先目录 Z 已被清理，但仍存在: err=%v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("期望下载根目录 root 被保留，实际异常: %v", err)
	}

	// 2. 中间目录存在同级其他季时，只清理空季目录，保留剧目录与同级季
	s1 := filepath.Join(root, "S", "沙丘", "Season 01")
	s2 := filepath.Join(root, "S", "沙丘", "Season 02")
	if err := os.MkdirAll(s1, 0o755); err != nil {
		t.Fatalf("创建 Season 01 失败: %v", err)
	}
	if err := os.MkdirAll(s2, 0o755); err != nil {
		t.Fatalf("创建 Season 02 失败: %v", err)
	}
	keepFile := filepath.Join(s2, "ep01.mkv")
	if err := os.WriteFile(keepFile, []byte("video"), 0o644); err != nil {
		t.Fatalf("创建保留文件失败: %v", err)
	}

	cleanupEmptyParentDirs(s1, root)

	if _, err := os.Stat(s1); !os.IsNotExist(err) {
		t.Fatalf("期望空目录 Season 01 已被删除")
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("期望 Season 02 及其文件完好保留: %v", err)
	}

	// 3. 目录不在 root 之下时绝不删除
	outside := t.TempDir()
	outsideSub := filepath.Join(outside, "should-stay")
	if err := os.MkdirAll(outsideSub, 0o755); err != nil {
		t.Fatalf("创建外部目录失败: %v", err)
	}
	cleanupEmptyParentDirs(outsideSub, root)
	if _, err := os.Stat(outsideSub); err != nil {
		t.Fatalf("期望下载根目录外的空目录不被删除: %v", err)
	}
}

func TestRemoveCompanionSubtitlesAndCleanup(t *testing.T) {
	root := t.TempDir()
	seasonDir := filepath.Join(root, "Z", "葬送的芙莉莲 (2023)", "Season 01")
	if err := os.MkdirAll(seasonDir, 0o755); err != nil {
		t.Fatalf("创建测试目录失败: %v", err)
	}

	ep1 := filepath.Join(seasonDir, "Frieren.S01E01.mkv")
	ep1Sub1 := filepath.Join(seasonDir, "Frieren.S01E01.zh.ass")
	ep1Sub2 := filepath.Join(seasonDir, "Frieren.S01E01.en.srt")
	ep10Sub := filepath.Join(seasonDir, "Frieren.S01E010.zh.ass")

	for _, p := range []string{ep1, ep1Sub1, ep1Sub2, ep10Sub} {
		if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
			t.Fatalf("写入测试文件失败: %v", err)
		}
	}

	_ = os.Remove(ep1)
	removeCompanionSubtitles(ep1)

	for _, gone := range []string{ep1Sub1, ep1Sub2} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("期望配套字幕 %s 已被联动删除", gone)
		}
	}
	if _, err := os.Stat(ep10Sub); err != nil {
		t.Fatalf("期望非同前缀的字幕 %s 不被误删: %v", ep10Sub, err)
	}

	// 删除最后一个文件后，空目录应一路清理到 root 之下
	_ = os.Remove(ep10Sub)
	cleanupEmptyParentDirs(seasonDir, root)
	if _, err := os.Stat(filepath.Join(root, "Z")); !os.IsNotExist(err) {
		t.Fatalf("期望外挂字幕清空后祖先空目录 Z 已被清理")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("期望下载根目录 root 保持完好: %v", err)
	}
}
