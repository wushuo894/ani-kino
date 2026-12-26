package app

import (
	"path/filepath"
	"testing"

	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store"
)

func TestPrivacyLockAndHiddenSources(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	box, err := secret.Open(dir)
	if err != nil {
		t.Fatalf("创建测试密钥失败: %v", err)
	}
	st, err := store.Open(dbPath, box)
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	defer st.Close()

	a := &App{store: st}

	// 保存两个播放源，其中一个设为隐藏
	if err := st.SaveSource(model.MediaSource{
		ID:         "src-visible",
		Name:       "公开源",
		Type:       model.SourceLocal,
		LocalPaths: []string{"/tmp/a"},
	}); err != nil {
		t.Fatalf("保存公开源失败: %v", err)
	}
	if err := st.SaveSource(model.MediaSource{
		ID:         "src-secret",
		Name:       "私密源",
		Type:       model.SourceLocal,
		LocalPaths: []string{"/tmp/b"},
		Hidden:     true,
	}); err != nil {
		t.Fatalf("保存私密源失败: %v", err)
	}

	// 初始状态：未解锁、未设 PIN、隐藏 1 个
	st0, err := a.GetPrivacyStatus()
	if err != nil {
		t.Fatalf("GetPrivacyStatus 失败: %v", err)
	}
	if st0.LockEnabled || st0.Unlocked || st0.HiddenSourceCount != 1 {
		t.Fatalf("初始状态不符合预期: %+v", st0)
	}

	// 未解锁时 ListSources 只返回公开源
	list, err := a.ListSources()
	if err != nil {
		t.Fatalf("ListSources 失败: %v", err)
	}
	if len(list) != 1 || list[0].ID != "src-visible" {
		t.Fatalf("未解锁时应仅返回公开源，实际: %+v", list)
	}

	// 设置非 4 位 PIN 应报错
	if _, err := a.SetPrivacyPin("", "123"); err == nil {
		t.Fatalf("期望 3 位 PIN 报错")
	}
	if _, err := a.SetPrivacyPin("", "12ab"); err == nil {
		t.Fatalf("期望含字母 PIN 报错")
	}

	// 设置 4 位数字 PIN，自动进入解锁态
	st1, err := a.SetPrivacyPin("", "2468")
	if err != nil {
		t.Fatalf("设置 PIN 失败: %v", err)
	}
	if !st1.LockEnabled || !st1.Unlocked {
		t.Fatalf("设置 PIN 后应启用且处于解锁态: %+v", st1)
	}

	// 解锁态下 ListSources 返回全部 2 个源
	listAll, err := a.ListSources()
	if err != nil {
		t.Fatalf("解锁态 ListSources 失败: %v", err)
	}
	if len(listAll) != 2 {
		t.Fatalf("解锁态应返回 2 个源，实际: %d", len(listAll))
	}

	// 立即重新锁定
	st2, err := a.LockPrivacy()
	if err != nil {
		t.Fatalf("LockPrivacy 失败: %v", err)
	}
	if st2.Unlocked {
		t.Fatalf("锁定后不应仍为解锁态")
	}

	// 锁定态不允许直接取消隐藏
	if _, err := a.SetSourceHidden("src-secret", false); err == nil {
		t.Fatalf("锁定态取消隐藏应被拦截")
	}

	// 错误 PIN 无法解锁
	if _, err := a.UnlockPrivacy("0000"); err == nil {
		t.Fatalf("错误 PIN 应解锁失败")
	}

	// 正确 PIN 解锁并取消隐藏
	if _, err := a.UnlockPrivacy("2468"); err != nil {
		t.Fatalf("正确 PIN 解锁失败: %v", err)
	}
	st3, err := a.SetSourceHidden("src-secret", false)
	if err != nil {
		t.Fatalf("解锁后取消隐藏失败: %v", err)
	}
	if st3.HiddenSourceCount != 0 {
		t.Fatalf("取消隐藏后隐藏计数应为 0，实际: %d", st3.HiddenSourceCount)
	}
}
