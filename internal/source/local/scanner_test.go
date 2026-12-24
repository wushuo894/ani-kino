package local

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanDirs_SkipsUnscrapedAndParsesSubtitles(t *testing.T) {
	root := t.TempDir()

	// 1. 已刮削番剧目录（含 tvshow.nfo、poster、fanart、Season 1、单集 NFO 与外挂 ASS 字幕）
	seriesDir := filepath.Join(root, "Frieren")
	seasonDir := filepath.Join(seriesDir, "Season 01")
	if err := os.MkdirAll(seasonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(seriesDir, "tvshow.nfo"), `
<tvshow>
  <title>葬送的芙莉莲</title>
  <plot>勇者一行人打倒魔王之后的故事。</plot>
  <rating>9.2</rating>
  <releasedate>2023-09-29</releasedate>
  <runtime>24</runtime>
  <genre>动画</genre>
  <genre>奇幻</genre>
</tvshow>`)
	mustWrite(t, filepath.Join(seriesDir, "poster.jpg"), "fake-poster")
	mustWrite(t, filepath.Join(seriesDir, "fanart.jpg"), "fake-fanart")
	mustWrite(t, filepath.Join(seasonDir, "Frieren S01E01.mkv"), "video-bytes")
	mustWrite(t, filepath.Join(seasonDir, "Frieren S01E01.nfo"), `
<episodedetails>
  <title>冒险的终点</title>
  <season>1</season>
  <episode>1</episode>
  <aired>2023-09-29</aired>
</episodedetails>`)
	mustWrite(t, filepath.Join(seasonDir, "Frieren S01E01.chs.ass"), "[Script Info]")

	// 2. 未刮削目录（无任何 .nfo，应直接跳过）
	unscrapedDir := filepath.Join(root, "UnscrapedAnime")
	if err := os.MkdirAll(unscrapedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(unscrapedDir, "ep01.mkv"), "video-bytes")

	res, err := ScanDirs("src-1", []string{root}, nil)
	if err != nil {
		t.Fatalf("ScanDirs failed: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("expected 1 scraped item, got %d", len(res.Items))
	}

	item := res.Items[0]
	if item.Title != "葬送的芙莉莲" || item.Premiered != "2023-09-29" || item.Runtime != 24 {
		t.Fatalf("unexpected item metadata: %+v", item)
	}
	eps := res.Episodes[item.ID]
	if len(eps) != 1 {
		t.Fatalf("expected 1 episode, got %d", len(eps))
	}
	if eps[0].EpisodeTitle != "冒险的终点" || len(eps[0].Subtitles) != 1 || eps[0].Subtitles[0].Language != "zh-Hans" {
		t.Fatalf("unexpected episode or subtitles: %+v", eps[0])
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
