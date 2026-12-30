package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source"
)

type visibilitySearchProvider struct {
	source.Provider
	search func(context.Context, model.MediaSource) ([]model.MediaItem, error)
}

// Types 将测试适配器注册为 Emby 播放源。
func (p visibilitySearchProvider) Types() []string { return []string{model.SourceEmby} }

// SearchItems 将每次查询交给测试控制响应时机。
func (p visibilitySearchProvider) SearchItems(ctx context.Context, src model.MediaSource, _ string) ([]model.MediaItem, error) {
	return p.search(ctx, src)
}

// TestRemoteSearchRespectsPrivacy 验证隐私锁在发起查询和接收结果时均生效。
func TestRemoteSearchRespectsPrivacy(t *testing.T) {
	a := openLineTestApp(t)
	for _, src := range []model.MediaSource{
		{ID: "visible", Type: model.SourceEmby},
		{ID: "hidden", Type: model.SourceEmby, Hidden: true},
		{ID: "unavailable", Type: model.SourceEmby},
	} {
		if err := a.store.SaveSource(src); err != nil {
			t.Fatal(err)
		}
	}

	hiddenStarted := make(chan struct{}, 2)
	release := make(chan struct{}, 1)
	defer close(release)
	a.registry = source.NewRegistry(visibilitySearchProvider{
		search: func(ctx context.Context, src model.MediaSource) ([]model.MediaItem, error) {
			switch src.ID {
			case "hidden":
				hiddenStarted <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			case "unavailable":
				return nil, errors.New("source unavailable")
			}
			return []model.MediaItem{{ID: "match"}}, nil
		},
	})
	assertVisibleResult := func(result model.RemoteSearchResult, err error) {
		t.Helper()
		if err != nil || len(result.Items) != 1 || result.Items[0].SourceID != "visible" || result.FailedSources != 1 {
			t.Fatalf("搜索应保留公开结果和失败数量：%+v, %v", result, err)
		}
	}
	assertVisibleResult(a.RefreshRemoteSearch(context.Background(), "", "match", false, 0))
	select {
	case <-hiddenStarted:
		t.Fatal("锁定时调用了隐藏源的搜索接口")
	default:
	}

	if _, err := a.UnlockPrivacy(""); err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		result model.RemoteSearchResult
		err    error
	}
	done := make(chan outcome, 1)
	partiallyVisible := make(chan struct{}, 1)
	// 保留隐藏源的请求，快源仍应先发布。重新锁定之后再放行隐藏源。
	go func() {
		result, err := a.searchRemoteItemsWithStatus(context.Background(), "", "match", false, func(update model.RemoteSearchResult) {
			for _, item := range update.Items {
				if item.SourceID == "visible" {
					select {
					case partiallyVisible <- struct{}{}:
					default:
					}
				}
			}
		})
		done <- outcome{result, err}
	}()
	select {
	case <-hiddenStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("解锁后没有查询隐藏源")
	}
	select {
	case <-partiallyVisible:
	case <-time.After(2 * time.Second):
		t.Fatal("公开源结果没有在慢源完成前发布")
	}
	if _, err := a.LockPrivacy(); err != nil {
		t.Fatal(err)
	}
	release <- struct{}{}
	response := <-done
	assertVisibleResult(response.result, response.err)
}

// TestRefreshRemoteSearchCancelsProvider verifies a canceled page request reaches the active source read.
func TestRefreshRemoteSearchCancelsProvider(t *testing.T) {
	a := openLineTestApp(t)
	src := model.MediaSource{ID: "source", Type: model.SourceEmby}
	if err := a.store.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	stopped := make(chan error, 1)
	a.registry = source.NewRegistry(visibilitySearchProvider{
		search: func(ctx context.Context, _ model.MediaSource) ([]model.MediaItem, error) {
			close(started)
			<-ctx.Done()
			stopped <- ctx.Err()
			return nil, ctx.Err()
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := a.RefreshRemoteSearch(ctx, src.ID, "match", false, 1)
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("查询没有到达播放源")
	}
	cancel()
	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("播放源未收到取消：%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后播放源查询仍未停止")
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("刷新返回了非取消结果：%v", err)
	}
}
