package app

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source"
)

// TestStreamCacheLifecycle 覆盖容量限制、过期回收及按源失效。
func TestStreamCacheLifecycle(t *testing.T) {
	a := &App{}
	for i := 0; i < 140; i++ {
		a.cacheStreamLocked(streamKey{source: "a", episode: strconv.Itoa(i)}, model.ResolvedStream{})
	}
	if len(a.resolveCache) != 128 {
		t.Fatal("直链缓存未按容量淘汰")
	}
	for k := range a.resolveCache {
		a.resolveCache[k] = resolvedStreamCacheEntry{expiresAt: time.Now().Add(-time.Second)}
	}
	k := streamKey{source: "b"}
	a.cacheStreamLocked(k, model.ResolvedStream{})
	if len(a.resolveCache) != 1 {
		t.Fatal("过期缓存未释放")
	}
	a.cacheStreamLocked(streamKey{source: "a"}, model.ResolvedStream{})
	a.invalidateStreams("a")
	if _, ok := a.resolveCache[k]; !ok || len(a.resolveCache) != 1 {
		t.Fatal("媒体源缓存隔离错误")
	}
}

type blockingResolver struct {
	source.Provider
	started chan struct{}
	release chan struct{}
}

// Types 将测试解析器注册到独立的源类型。
func (r *blockingResolver) Types() []string { return []string{"blocking"} }

// ResolveStream 用通道控制预解析完成时机，允许调用方先取消等待。
func (r *blockingResolver) ResolveStream(ctx context.Context, _ model.MediaSource, _, _ string) (*model.ResolvedStream, error) {
	select {
	case r.started <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-r.release:
		return &model.ResolvedStream{URL: "ready"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TestStreamFlight 预热取消后仍能合并播放请求，旧请求不得覆盖源变更后的缓存。
func TestStreamFlight(t *testing.T) {
	r := &blockingResolver{started: make(chan struct{}, 2), release: make(chan struct{})}
	a := &App{registry: source.NewRegistry(r)}
	src := model.MediaSource{ID: "a", Type: "blocking"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	warm, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { _, err := a.resolveStreamCached(warm, src, "i", "e"); done <- err }()
	select {
	case <-r.started:
	case <-ctx.Done():
		t.Fatal("预热请求未启动")
	}
	stop()
	if err := <-done; err != context.Canceled {
		t.Fatalf("预热取消错误: %v", err)
	}
	close(r.release)
	got, err := a.resolveStreamCached(ctx, src, "i", "e")
	if err != nil || got == nil || got.URL != "ready" || len(r.started) != 0 {
		t.Fatal("未复用预热请求")
	}
	a.invalidateStreams(src.ID)
	if _, err := a.resolveStreamCached(ctx, src, "i", "e"); err != nil || len(r.started) != 1 {
		t.Fatal("源变更后未重新解析")
	}
}
