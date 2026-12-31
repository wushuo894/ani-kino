package local

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
)

// TestSeasonDirectoryLabels 确认带说明的季目录可以识别，作品和单集名不会被误判。
func TestSeasonDirectoryLabels(t *testing.T) {
	for name, want := range map[string]int{
		"Season 01 [01.化物语]": 1, "Season 00 [特别篇]": 0, "S10【外传季&怪物季】": 10,
		"第 4 季": 4, "Specials": 0, "Season 01 Movie": -1, "S01E01 [篇章]": -1, "[05.倾物语]": -1,
	} {
		if got, ok := ParseSeasonDirName(name); ok != (want >= 0) || ok && got != want {
			t.Errorf("%s: got (%d, %t), want %d", name, got, ok, want)
		}
	}
}

// TestNestedSeasonDiscovery 按真实目录结构模拟无 NFO 多篇章剧集，文件名中的显式编号优先。
func TestNestedSeasonDiscovery(t *testing.T) {
	root := filepath.Join(t.TempDir(), "物语系列 (2009)")
	for _, file := range []string{
		"Season 00 [特别篇]/S00E01.mkv",
		"Season 01 [01.化物语]/[VCB-S]Bakemonogatari[S01E15][Hi10p].mkv",
		"Season 04 [物语系列第二季合集]/[04.猫物语(白)]/EP02.mkv",
		"Season 04 [物语系列第二季合集]/[09.花物语]/S04E31 [字幕组][05].mkv",
		"Season 10 [外传季&怪物季]/[18.忍物语]/S10E14.mkv",
	} {
		p := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	opts := ScanOptions{IncludeUnscraped: true}
	result, err := ScanDirsWithContext(t.Context(), "test", []string{root}, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].MediaType != model.MediaSeries || result.Items[0].Title != "物语系列" || result.Items[0].Year != 2009 {
		t.Fatalf("unexpected series: %+v", result.Items)
	}
	checkSeasonNumbers(t, result.Episodes[result.Items[0].ID])
	// 同一批文件通过远程清单扫描时也应读取篇章子目录。
	fs := seasonDirectoryFS{}
	entries, err := fs.ReadDir(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	episodes, err := collectRemoteSeries(t.Context(), fs, "test", entries, true)
	if err != nil {
		t.Fatal(err)
	}
	sortEpisodes(episodes)
	checkSeasonNumbers(t, episodes)
}

// checkSeasonNumbers 同时检查特别篇、季号继承和跨篇章的连续集号。
func checkSeasonNumbers(t *testing.T, episodes []model.EpisodeItem) {
	t.Helper()
	want := [][2]int{{0, 1}, {1, 15}, {4, 2}, {4, 31}, {10, 14}}
	if len(episodes) != len(want) {
		t.Fatalf("got %d episodes, want %d", len(episodes), len(want))
	}
	for i, ep := range episodes {
		if ep.Season != want[i][0] || ep.Episode != float64(want[i][1]) {
			t.Errorf("%s: S%dE%g, want %v", ep.FileName, ep.Season, ep.Episode, want[i])
		}
	}
}

type seasonDirectoryFS struct{ mediafs.FS }

// ReadDir 用测试目录构造远程文件清单，无需连接网络。
func (seasonDirectoryFS) ReadDir(_ context.Context, dir string) ([]mediafs.Entry, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	entries := make([]mediafs.Entry, 0, len(files))
	for _, f := range files {
		entries = append(entries, mediafs.Entry{Name: f.Name(), Path: filepath.Join(dir, f.Name()), IsDir: f.IsDir()})
	}
	return entries, nil
}
