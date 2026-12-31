package app

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/player"
)

// TestPartNavigation 切卷留在当前版本，播完整集才进入下一集，不将另一版本误认为后续内容。
func TestPartNavigation(t *testing.T) {
	eps := []model.EpisodeItem{
		{ID: "a", Episode: 1, PartGroupID: "a", PartIndex: 1, PartCount: 2},
		{ID: "a2", Episode: 1, PartGroupID: "a", PartIndex: 2, PartCount: 2},
		{ID: "b", Episode: 1, PartGroupID: "b", PartIndex: 1, PartCount: 2},
		{ID: "b2", Episode: 1, PartGroupID: "b", PartIndex: 2, PartCount: 2},
		{ID: "next", Episode: 2},
	}
	// 关闭跨集连播不应截断分卷，开启时也不能越过队列末尾。
	for _, enabled := range []bool{false, true} {
		if part, advance := autoPlayDecision(&eps[0], &eps[1], enabled); !part || !advance {
			t.Fatal("第一卷结束后应继续第二卷")
		}
		if part, advance := autoPlayDecision(&eps[1], &eps[4], enabled); part || advance != enabled {
			t.Fatal("最后一卷之后应遵循跨集设置")
		}
		if part, advance := autoPlayDecision(&eps[4], nil, enabled); part || advance {
			t.Fatal("末集结束后应该停止")
		}
	}
	for from, want := range map[string]string{"a": "a2", "b": "b2", "a2": "next", "b2": "next"} {
		if next := findNextEpisodeInSlice(eps, from); next == nil || next.ID != want {
			t.Fatalf("%s 后应为 %s，实际为 %v", from, want, next)
		}
	}
	if findNextEpisodeInSlice(eps, "next") != nil || findPrevEpisodeInSlice(eps, "b") != nil {
		t.Fatal("不应越过队列边界")
	}
	for from, want := range map[string]string{"a2": "a", "b2": "b", "next": "a2"} {
		if prev := findPrevEpisodeInSlice(eps, from); prev == nil || prev.ID != want {
			t.Fatalf("%s 前应为 %s，实际为 %v", from, want, prev)
		}
	}
}

// TestPartProgressVisibleBeforeUpload 验证远端停止请求尚未返回时，两个列表都能读到本次退出位置。
func TestPartProgressVisibleBeforeUpload(t *testing.T) {
	stopping := make(chan struct{})
	release := make(chan struct{})
	a, src := newPlaybackTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(map[string]string{"Id": "cd2"})
			return
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload["ItemId"] != "cd2" || payload["MediaSourceId"] != "ms2" {
			t.Errorf("%s 未使用当前分卷的条目和媒体源：%v", r.URL.Path, payload)
		}
		if r.URL.Path == "/Sessions/Playing/Stopped" {
			close(stopping)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	defer close(release)
	p := a.newPlaybackProgress(src, a.playbackReporter(src), model.WatchHistoryItem{
		SourceID: src.ID, SourceType: src.Type, ItemID: "film", EpisodeID: "cd2", Title: "电影",
	})
	p.mediaSourceID = "ms2"
	p.sample(player.PlaybackSample{DurationSec: 120})
	p.finish(42, 120, false, false)
	select {
	case <-stopping:
	case <-time.After(3 * time.Second):
		t.Fatal("未收到停止上报")
	}
	for _, resumeOnly := range []bool{true, false} {
		got := a.withPendingPlayback(nil, src.ID, 24, resumeOnly)
		if len(got) != 1 || got[0].EpisodeID != "cd2" || got[0].PositionSec != 42 || got[0].ProgressPct != 35 {
			t.Fatalf("续播模式 %v 未展示待同步进度：%+v", resumeOnly, got)
		}
	}
}
