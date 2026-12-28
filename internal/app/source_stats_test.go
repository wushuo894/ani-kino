package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/plugin"
	"github.com/wushuo894/ani-kino/internal/source"
)

// 同类插件的离线来源等待超时时，其他来源的计数和本地源列表可以正常返回。
func TestSourceStatisticsDoNotWaitForOtherSources(t *testing.T) {
	offlineStarted := make(chan struct{})
	var failAvailable atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/offline" {
			close(offlineStarted)
			<-r.Context().Done()
			return
		}
		if failAvailable.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, "42")
	}))
	defer server.Close()
	defer server.CloseClientConnections()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(`
module.exports = {
  isOnline: () => true,
  countItems: src => {
    const response = anikino.http.request({url: src.url});
    if (response.status !== 200) throw new Error('count unavailable');
    return Number(response.body);
  }
};
`), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter := plugin.NewSourceAdapter(model.PluginManifest{
		ID: "test-source", SourceType: "test-source", Permissions: []string{"http"}, Capabilities: []string{"count"},
	}, dir, nil)
	a := openLineTestApp(t)
	a.registry = source.NewRegistry(adapter)
	for _, id := range []string{"offline", "available"} {
		if err := a.store.SaveSource(model.MediaSource{
			ID: id, Name: id, Type: "test-source", URL: server.URL + "/" + id,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.ListSources(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-offlineStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("offline source did not begin its request")
	}

	// 轮询相同的本地接口，读取已完成的快照；离线请求仍在进行。
	waitForSourceCount(t, a, false)

	// 已有统计时，即使后续同源刷新失败，也要保持上一次成功值。
	failAvailable.Store(true)
	a.countMu.Lock()
	a.remoteCounts["available"].expiresAt = time.Time{}
	a.countMu.Unlock()
	if _, err := a.ListSources(); err != nil {
		t.Fatal(err)
	}
	waitForSourceCount(t, a, true)
}

// waitForSourceCount 等待快源的统计完成，并确保慢源没有先结束。
func waitForSourceCount(t *testing.T, a *App, expectFailure bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.countMu.RLock()
		ready := a.remoteCounts["available"].countKnown && !a.remoteCounts["available"].fetching
		offlineFetching := a.remoteCounts["offline"].fetching
		a.countMu.RUnlock()
		if ready {
			if !offlineFetching {
				t.Fatal("available source was blocked until the offline request ended")
			}
			list, err := a.ListSources()
			if err != nil {
				t.Fatal(err)
			}
			for _, src := range list {
				if src.ID == "available" && (src.ItemCount != 42 || src.ItemCountUnknown) {
					t.Fatalf("available count lost after refresh failure=%t: %+v", expectFailure, src)
				}
				if src.ID == "offline" && !src.ItemCountUnknown {
					t.Fatal("offline source should not present an unknown count as zero")
				}
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("available source count never settled (refresh failure=%t)", expectFailure)
}
