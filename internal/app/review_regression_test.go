package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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
		if err := a.applyDM(req, sample, "", "src", "", 1, true, 0, model.DanmakuMatchInfo{MatchMode: "manual"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("过期请求未取消 %v", err)
		}
	}
	check(first)
	a.dmRequest = danmakuRequest{token: make(chan struct{}), seq: second.seq}
	check(second)
}

// 本地源起播前应实时发现扫描后新增的外挂字幕，并与数据库旧记录去重合并。
func TestCollectPlayableSubtitles_RediscoverAndDedup(t *testing.T) {
	dir := t.TempDir()
	videoPath := filepath.Join(dir, "series.mkv")
	chsPath := filepath.Join(dir, "series.chs.srt")
	enPath := filepath.Join(dir, "series.en.srt")
	for _, p := range []string{videoPath, chsPath, enPath} {
		if err := os.WriteFile(p, []byte("dummy"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 模拟数据库仅记录了简体字幕，英文字幕是扫描后新增的
	ep := model.EpisodeItem{
		ID:       "ep1",
		Season:   1,
		Episode:  1,
		FilePath: videoPath,
		Subtitles: []model.SubtitleTrack{
			{Title: "chs", FilePath: chsPath},
			{Title: "deleted", FilePath: filepath.Join(dir, "series.deleted.srt")},
		},
	}
	got := collectPlayableSubtitles(model.SourceLocal, []model.EpisodeItem{ep}, ep)
	if len(got) != 2 {
		t.Fatalf("expected 2 deduplicated subtitles (chs + en), got %d: %#v", len(got), got)
	}
}
