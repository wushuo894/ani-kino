package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source/plex"
	"github.com/wushuo894/ani-kino/internal/store"
)

// 未在弹窗确认的服务器不应收到任何请求，确认后的失败必须向用户报告。
func TestHistoryScopeAndFailure(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(503) }))
	defer server.Close()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveSource(model.MediaSource{ID: "p", Name: "Plex", URL: server.URL, Type: model.SourcePlex}); err != nil {
		t.Fatal(err)
	}
	a := App{store: db, plex: plex.NewClient(nil)}
	if err := a.ClearWatchHistory("", nil); err != nil || calls.Load() != 0 {
		t.Fatalf("本机清理越界 %v", err)
	}
	if err := a.ClearWatchHistory("", []string{"p"}); err == nil || calls.Load() != 1 {
		t.Fatalf("远端错误未传递 %v", err)
	}
}

// 异步弹幕返回时不能覆盖更新的操作或新播放实例。
func TestStaleDanmakuRequest(t *testing.T) {
	a := App{dmRequest: danmakuRequest{token: make(chan struct{})}}
	first := a.beginDM()
	second := a.beginDM()
	check := func(req danmakuRequest) {
		sample := []danmaku.Comment{{TimeSec: 1, Mode: 1, Color: 0xFFFFFF, Text: "test"}}
		if err := a.applyDM(req, sample, "", "src", "", 1, true, 0); !errors.Is(err, context.Canceled) {
			t.Fatalf("过期请求未取消 %v", err)
		}
	}
	check(first)
	a.dmRequest = danmakuRequest{token: make(chan struct{}), seq: second.seq}
	check(second)
}
