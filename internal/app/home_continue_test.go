package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source"
)

type progressiveHistoryProvider struct {
	source.Provider
	source.HistoryProvider
	releaseSlow chan struct{}
}

func (p progressiveHistoryProvider) Types() []string { return []string{"test-continue"} }

// ListContinueWatching 模拟正常、空列表和超时失败的来源。
func (p progressiveHistoryProvider) ListContinueWatching(ctx context.Context, src model.MediaSource, _ int) ([]model.ContinueWatchingItem, error) {
	switch src.ID {
	case "slow":
		select {
		case <-p.releaseSlow:
			return nil, errors.New("offline")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	case "empty":
		return nil, nil
	default:
		return []model.ContinueWatchingItem{{Item: model.MediaItem{ID: "fresh"}, UpdatedAt: 20}}, nil
	}
}

// TestHomeContinuePublishesWithoutSlowSource 验证慢源不会卡住快源，失败和空列表走不同的缓存处理。
func TestHomeContinuePublishesWithoutSlowSource(t *testing.T) {
	a := openLineTestApp(t)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	a.registry = source.NewRegistry(progressiveHistoryProvider{releaseSlow: release})
	for _, id := range []string{"fast", "slow", "empty", "hidden"} {
		if err := a.store.SaveSource(model.MediaSource{ID: id, Type: "test-continue", Hidden: id == "hidden"}); err != nil {
			t.Fatal(err)
		}
	}
	cached := []model.ContinueWatchingItem{
		{Item: model.MediaItem{ID: "last-good", SourceID: "slow"}, UpdatedAt: 10},
		{Item: model.MediaItem{ID: "removed", SourceID: "empty"}, UpdatedAt: 9},
		{Item: model.MediaItem{ID: "private", SourceID: "hidden"}, UpdatedAt: 8},
	}
	updates := make(chan []model.ContinueWatchingItem, 4)
	final := make(chan []model.ContinueWatchingItem, 1)
	go func() {
		items, err := a.aggregateHomeContinueWatching(24, cached, nil, func(items []model.ContinueWatchingItem) { updates <- items })
		if err != nil {
			t.Error(err)
		}
		final <- items
	}()
	tick := time.NewTimer(2 * time.Second)
	defer tick.Stop()
	for found := false; !found; {
		select {
		case items := <-updates:
			found = slices.ContainsFunc(items, func(item model.ContinueWatchingItem) bool { return item.Item.ID == "fresh" })
		case <-tick.C:
			t.Fatal("快源没有在慢源完成前更新")
		}
	}
	close(release)
	items := <-final
	if len(items) != 2 || items[0].Item.SourceID != "fast" || items[1].Item.ID != "last-good" {
		t.Fatalf("聚合排序、旧记录保留或空列表清理有误：%+v", items)
	}
}
