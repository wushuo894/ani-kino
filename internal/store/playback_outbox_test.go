package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestOpenMigratesLegacyPlaybackOutbox(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	st, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	saveHistorySource(t, st, "source", model.SourceEmby)
	entry := PendingPlayback{
		History:    model.WatchHistoryItem{SourceID: "source", ItemID: "item", PositionSec: 60},
		EpisodeKey: "episode",
		Revision:   "old",
	}
	if err := st.SavePendingPlayback(ctx, entry); err != nil {
		t.Fatal(err)
	}
	// 保留旧数据，只还原为日志里缺少 pending 列的表结构。
	if _, err := st.db.Exec(`ALTER TABLE playback_outbox DROP COLUMN pending`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	pending, err := reopened.ListPendingPlayback(ctx, "")
	if err != nil || len(pending) != 1 || pending[0].Revision != entry.Revision || pending[0].History.PositionSec != entry.History.PositionSec {
		t.Fatalf("旧进度未完整保留：%+v, %v", pending, err)
	}
	if removed, err := reopened.ConfirmPendingPlayback(ctx, pending[0], false); err != nil || !removed {
		t.Fatalf("旧进度未能确认：removed=%t, err=%v", removed, err)
	}
	pending, err = reopened.ListPendingPlayback(ctx, "")
	if err != nil || len(pending) != 0 {
		t.Fatalf("已确认进度仍待补传：%+v, %v", pending, err)
	}
}
