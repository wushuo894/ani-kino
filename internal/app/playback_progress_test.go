package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/source/emby"
	"github.com/wushuo894/ani-kino/internal/store"
)

type playbackTestCall struct {
	path    string
	payload map[string]any
}

// newPlaybackTestApp 连到模拟 Emby 服务，使用真实适配器和 SQLite 队列。
func newPlaybackTestApp(t *testing.T, handler http.HandlerFunc) (*App, model.MediaSource) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	box, err := secret.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(":memory:", box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	client := emby.NewClient(nil)
	a := &App{store: st, emby: client, registry: source.NewDefaultRegistry(st, client, nil, nil)}
	t.Cleanup(a.stopPlaybackReports)
	src := model.MediaSource{ID: "src", Name: "Emby", Type: model.SourceEmby, URL: server.URL, UserID: "u", Token: "token"}
	if err := st.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	return a, src
}

// TestPlaybackReportsOrderedAndCoalesced 验证暂停、回退和停止按实际操作顺序上报。
func TestPlaybackReportsOrderedAndCoalesced(t *testing.T) {
	calls := make(chan playbackTestCall, 10)
	releasePause := make(chan struct{})
	a, src := newPlaybackTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"Id":"episode","UserData":{"PlaybackPositionTicks":0}}`))
			return
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		calls <- playbackTestCall{r.URL.Path, payload}
		if payload["EventName"] == "pause" {
			select {
			case <-releasePause:
			case <-r.Context().Done():
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	nextCall := func() playbackTestCall {
		t.Helper()
		select {
		case call := <-calls:
			return call
		case <-time.After(3 * time.Second):
			t.Fatal("未收到播放上报")
			return playbackTestCall{}
		}
	}
	p := a.newPlaybackProgress(src, a.playbackReporter(src), model.WatchHistoryItem{
		SourceID: src.ID, ItemID: "item", EpisodeID: "episode::version", SourceType: src.Type,
	})
	p.sample(player.PlaybackSample{DurationSec: 120})
	if call := nextCall(); call.path != "/Sessions/Playing" || call.payload["PlaySessionId"] != p.id {
		t.Fatalf("首条上报应为开播：%+v", call)
	}
	p.sample(player.PlaybackSample{PositionSec: 45, DurationSec: 120, Paused: true})
	if call := nextCall(); call.payload["EventName"] != "pause" || call.payload["IsPaused"] != true {
		t.Fatalf("暂停状态未上报：%+v", call)
	}
	p.sample(player.PlaybackSample{PositionSec: 50, DurationSec: 120, Paused: true, Seeked: true})
	p.sample(player.PlaybackSample{PositionSec: 20, DurationSec: 120, Paused: true, Seeked: true})
	p.finish(20, 120, false, false)
	before, err := a.store.GetPendingPlayback(context.Background(), src.ID, "episode")
	if err != nil || before == nil || before.History.PositionSec != 20 {
		t.Fatalf("停止位置应先写入本机：%+v，错误：%v", before, err)
	}
	close(releasePause)
	if call := nextCall(); call.path != "/Sessions/Playing/Stopped" || call.payload["PositionTicks"] != float64(200_000_000) {
		t.Fatalf("停止应合并待发进度并保留回退后的位置：%+v", call)
	}
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("未完成停止上报")
	}
	if pending, err := a.store.GetPendingPlayback(context.Background(), src.ID, "episode"); err != nil || pending != nil {
		t.Fatalf("已确认记录应清除：%+v，错误：%v", pending, err)
	}
	if cached, err := a.store.GetPlaybackCheckpoint(context.Background(), src.ID, "episode"); err != nil ||
		cached == nil || cached.History.PositionSec != 20 {
		t.Fatalf("已确认的进度仍应可离线续播：%+v，错误：%v", cached, err)
	}
}

// TestPlaybackRetryProtectsRemoteBookmark 验证旧的本机进度不会覆盖另一台设备的回退操作。
func TestPlaybackRetryProtectsRemoteBookmark(t *testing.T) {
	var changed atomic.Bool
	var writes atomic.Int32
	a, src := newPlaybackTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			body := `{"Id":"episode","UserData":{"PlaybackPositionTicks":200000000,"LastPlayedDate":"2024-01-02T03:04:05Z"}}`
			if changed.Load() {
				body = `{"Id":"episode","UserData":{"PlaybackPositionTicks":50000000,"LastPlayedDate":"2024-01-02T03:04:20Z"}}`
			}
			_, _ = w.Write([]byte(body))
			return
		}
		writes.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	ctx := context.Background()
	base, err := a.readPlaybackBookmark(ctx, src, "item", "episode")
	if err != nil {
		t.Fatal(err)
	}
	entry := store.PendingPlayback{
		History:    model.WatchHistoryItem{SourceID: src.ID, ItemID: "item", EpisodeID: "episode", PositionSec: 30},
		EpisodeKey: "episode", Revision: "old", Account: playbackAccount(src), Base: &base, SessionID: "session",
	}
	if err := a.store.SavePendingPlayback(ctx, entry); err != nil {
		t.Fatal(err)
	}
	a.retryPlaybackProgress(ctx)
	if writes.Load() != 1 {
		t.Fatalf("远端基准未变时应补传，实际请求 %d 次", writes.Load())
	}
	entry.Revision = "conflicted"
	if err := a.store.SavePendingPlayback(ctx, entry); err != nil {
		t.Fatal(err)
	}
	changed.Store(true)
	a.retryPlaybackProgress(ctx)
	if writes.Load() != 1 {
		t.Fatalf("远端已回退时不应补传，实际请求 %d 次", writes.Load())
	}
	if pending, err := a.store.GetPendingPlayback(ctx, src.ID, "episode"); err != nil || pending != nil {
		t.Fatalf("过期的待传进度应撤销：%+v，错误：%v", pending, err)
	}
}
