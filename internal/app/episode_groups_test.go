package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source/local"
)

// TestDirectoryEpisodeGroup 模拟自动发现、明确绑定、恢复默认与缺失目录文件。
func TestDirectoryEpisodeGroup(t *testing.T) {
	dir := t.TempDir()
	src := &model.MediaSource{ID: "test", Type: model.SourceLocal}
	item := model.MediaItem{MediaType: model.MediaSeries, DirPath: dir}
	name := filepath.Join(dir, model.EpisodeGroupFilename)
	raw := `{"groups":[{"order":0,"episodes":[{"name":"特别篇"}]}]}`
	if err := os.WriteFile(name, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		id                   string
		locked, manual, read bool
	}{
		{"", false, false, true}, {"", true, false, false}, {"", false, true, false},
		{"https://raw.githubusercontent.com/example/repo/main/group.json", false, false, false},
		{model.LocalEpisodeGroupID, true, true, true},
	} {
		item.MetadataLocked, item.EpisodeGroupID = test.locked, test.id
		data, err := resolveEpisodeGroup(t.Context(), src, item, nil, nil, test.manual)
		if err != nil || test.read != (string(data) == raw) {
			t.Fatalf("%+v: %s %v", test, data, err)
		}
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveEpisodeGroup(t.Context(), src, item, nil, nil, true); err == nil {
		t.Fatal("missing group file was ignored")
	}
}

// TestEpisodeGroupOriginalNumbers 确认切换剧集组时，绝对顺序与特殊篇章编号从文件恢复，ID 不变。
func TestEpisodeGroupOriginalNumbers(t *testing.T) {
	eps := []model.EpisodeItem{
		{ID: "a", FilePath: "root/Season 04 [篇章]/[花物语]/EP31.mkv", Season: 1, Episode: 2},
		{ID: "b", FilePath: "root/Season 04 [篇章]/S00E01.mkv", Season: 1, Episode: 7},
	}
	local.RestoreSourceNumbers("root", eps)
	if eps[0].Season != 4 || eps[0].Episode != 31 || eps[1].Season != 0 || eps[1].Episode != 1 || eps[0].ID != "a" {
		t.Fatalf("wrong numbers: %+v", eps)
	}
}
