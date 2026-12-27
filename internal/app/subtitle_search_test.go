package app

import (
	"context"
	"errors"
	"testing"
)

// TestSubtitleSearchSession 验证旧会话取消后拒绝迟到的请求，不影响独立的新搜索。
func TestSubtitleSearchSession(t *testing.T) {
	a := &App{}
	old, next := a.BeginSubtitleSearch(), a.BeginSubtitleSearch()
	defer a.CancelSubtitleSearch(next)
	v, _ := a.subtitleSearches.Load(old)
	a.CancelSubtitleSearch(old)
	if v.(*subtitleSearch).ctx.Err() != context.Canceled {
		t.Fatal("在途请求没有收到取消信号")
	}
	if _, err := a.SearchSubtitleTerm(old, "", "old", 0, 0, 0, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("旧会话仍可搜索: %v", err)
	}
	if _, ok := a.subtitleSearches.Load(next); !ok {
		t.Fatal("新会话被误取消")
	}
}
