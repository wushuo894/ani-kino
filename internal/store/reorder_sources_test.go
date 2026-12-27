package store

import (
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestStore_ReorderSources(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "test.db"), nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	for _, s := range []model.MediaSource{
		{ID: "s1", Name: "Source 1", Type: model.SourceLocal},
		{ID: "s2", Name: "Source 2", Type: model.SourceEmby, URL: "https://emby.example"},
		{ID: "s3", Name: "Source 3", Type: model.SourcePlex, URL: "https://plex.example", Hidden: true},
	} {
		if err := st.SaveSource(s); err != nil {
			t.Fatalf("save %s: %v", s.ID, err)
		}
	}

	// 只传可见源（s2, s1），验证重排结果生效且未传入的隐藏源 s3 保留在末尾
	if err := st.ReorderSources([]string{"s2", "s1"}); err != nil {
		t.Fatalf("reorder: %v", err)
	}
	list, err := st.ListSources()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 3 || list[0].ID != "s2" || list[1].ID != "s1" || list[2].ID != "s3" {
		t.Fatalf("unexpected order: %+v", list)
	}

	// 新建播放源应自动排在末尾而非插队到首位
	if err := st.SaveSource(model.MediaSource{ID: "s4", Name: "Source 4", Type: model.SourceLocal}); err != nil {
		t.Fatalf("save s4: %v", err)
	}
	list2, err := st.ListSources()
	if err != nil {
		t.Fatalf("list2: %v", err)
	}
	if len(list2) != 4 || list2[3].ID != "s4" {
		t.Fatalf("new source should append to end, got: %+v", list2)
	}
}

func TestNormalizeSourceLines_DedupsURLAndPreservesActive(t *testing.T) {
	lines, active := normalizeSourceLines([]model.SourceLine{
		{ID: "l1", Name: "主线路", URL: "https://Emby.Example.com:8096/"},
		{ID: "l2", Name: "重复线路", URL: "https://emby.example.com:8096"},
		{ID: "l3", Name: "备用线路", URL: "https://hk.example.com:8096/"},
	}, "l2")

	if len(lines) != 2 {
		t.Fatalf("expected 2 unique lines, got %d: %+v", len(lines), lines)
	}
	if active != "l1" {
		t.Fatalf("expected active migrated to l1, got %q", active)
	}
	if lines[0].URL != "https://Emby.Example.com:8096" || lines[1].URL != "https://hk.example.com:8096" {
		t.Fatalf("unexpected normalized URLs: %+v", lines)
	}
}
