package main

import (
	"testing"

	"github.com/wushuo894/ani-kino/internal/danmaku"
)

func TestDeriveAnchorEpisodeID(t *testing.T) {
	anchor := danmakuAnchor{
		SourceURL: "https://api.dandanplay.net",
		EpisodeID: 25000853010001,
		Season:    1,
		Episode:   1,
		EpIndex:   0,
		Manual:    true,
	}

	// 切到下一集：epid + 1
	if got, ok := deriveAnchorEpisodeID(anchor, 1, 2, 1); !ok || got != 25000853010002 {
		t.Fatalf("next episode derive failed: got=%d ok=%v", got, ok)
	}
	// 跳到第 5 集：epid + 4
	if got, ok := deriveAnchorEpisodeID(anchor, 1, 5, 4); !ok || got != 25000853010005 {
		t.Fatalf("jump episode derive failed: got=%d ok=%v", got, ok)
	}
	// 跨季不推导
	if _, ok := deriveAnchorEpisodeID(anchor, 2, 1, 12); ok {
		t.Fatalf("expected cross-season derive to fail")
	}
	// 小数集（如 12.5 总集篇）不推导
	if _, ok := deriveAnchorEpisodeID(anchor, 1, 12.5, 12); ok {
		t.Fatalf("expected fractional episode derive to fail")
	}
	// 无集号时回退使用列表下标差推导
	idxAnchor := danmakuAnchor{
		SourceURL: "https://api.dandanplay.net",
		EpisodeID: 10001,
		Season:    1,
		Episode:   0,
		EpIndex:   2,
	}
	if got, ok := deriveAnchorEpisodeID(idxAnchor, 1, 0, 3); !ok || got != 10002 {
		t.Fatalf("index fallback derive failed: got=%d ok=%v", got, ok)
	}
}

func TestDanmakuAnchorManualPriority(t *testing.T) {
	app := &App{}
	manual := danmakuAnchor{
		SourceURL: "https://manual.example",
		EpisodeID: 20001,
		Season:    1,
		Episode:   1,
		Manual:    true,
	}
	app.saveDanmakuAnchor("src1", "item1", manual)

	// 非手动自动匹配不应覆盖已有手动锚点
	app.saveDanmakuAnchor("src1", "item1", danmakuAnchor{
		SourceURL: "https://auto.example",
		EpisodeID: 90001,
		Season:    1,
		Episode:   2,
		Manual:    false,
	})
	got, ok := app.lookupDanmakuAnchor("src1", "item1", 1)
	if !ok || got.SourceURL != "https://manual.example" || got.EpisodeID != 20001 {
		t.Fatalf("manual anchor should not be overwritten by auto anchor: %#v", got)
	}
}

func TestPrefetchInvalidatedAndRejectedByManualAnchor(t *testing.T) {
	app := &App{}
	wrongSample := []danmaku.Comment{{TimeSec: 1, Mode: 1, Color: 0xFFFFFF, Text: "wrong"}}
	rightSample := []danmaku.Comment{{TimeSec: 1, Mode: 1, Color: 0xFFFFFF, Text: "right"}}

	// 1. 后台先按错误自动匹配预加载了第 2 集
	app.storePrefetchedDanmaku("src1", "item1", "ep2", prefetchedDanmaku{
		Comments:    wrongSample,
		SourceURL:   "https://auto-wrong.example",
		MatchedEpID: 90002,
		Manual:      false,
	})

	// 2. 用户在第 1 集手动修正了弹幕锚点 -> 自动清理同作品旧预加载缓存
	manual := danmakuAnchor{
		SourceURL: "https://manual.example",
		EpisodeID: 20001,
		Season:    1,
		Episode:   1,
		EpIndex:   0,
		Manual:    true,
	}
	app.saveDanmakuAnchor("src1", "item1", manual)

	derivedID, canDerive := deriveAnchorEpisodeID(manual, 1, 2, 1)
	if _, hit := app.takePrefetchedDanmaku("src1", "item1", "ep2", manual, true, derivedID, canDerive); hit {
		t.Fatalf("stale prefetch should have been invalidated when saving manual anchor")
	}

	// 3. 即使并发在途的旧预加载晚一步写回缓存，消费校验也必须拒绝它
	app.storePrefetchedDanmaku("src1", "item1", "ep2", prefetchedDanmaku{
		Comments:    wrongSample,
		SourceURL:   "https://auto-wrong.example",
		MatchedEpID: 90002,
		Manual:      false,
	})
	if _, hit := app.takePrefetchedDanmaku("src1", "item1", "ep2", manual, true, derivedID, canDerive); hit {
		t.Fatalf("mismatched prefetch should be rejected against manual anchor")
	}

	// 4. 与手动锚点推导结果一致的预加载缓存应正常命中
	app.storePrefetchedDanmaku("src1", "item1", "ep2", prefetchedDanmaku{
		Comments:    rightSample,
		SourceURL:   "https://manual.example",
		MatchedEpID: 20002,
		Manual:      true,
	})
	if got, hit := app.takePrefetchedDanmaku("src1", "item1", "ep2", manual, true, derivedID, canDerive); !hit || got.MatchedEpID != 20002 {
		t.Fatalf("matching prefetch should hit: hit=%v got=%#v", hit, got)
	}
}
