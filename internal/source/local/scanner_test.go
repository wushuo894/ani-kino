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

func TestScanDirs_SupportsSTRMAndResolveTarget(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "CloudAnime")
	seasonDir := filepath.Join(seriesDir, "Season 01")
	if err := os.MkdirAll(seasonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(seriesDir, "tvshow.nfo"), `<tvshow><title>云端番剧测试</title></tvshow>`)
	strmHTTP := filepath.Join(seasonDir, "CloudAnime S01E01.strm")
	mustWrite(t, strmHTTP, "\xef\xbb\xbf# comment line\n\nhttps://alist.example.com/d/anime/ep01.mkv?sign=abc\n")
	mustWrite(t, filepath.Join(seasonDir, "CloudAnime S01E01.chs.ass"), "[Script Info]")

	strmRel := filepath.Join(seasonDir, "CloudAnime S01E02.strm")
	mustWrite(t, strmRel, "../media/ep02.mkv\n")

	res, err := ScanDirs("src-strm", []string{root}, nil)
	if err != nil {
		t.Fatalf("ScanDirs failed: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(res.Items))
	}
	eps := res.Episodes[res.Items[0].ID]
	if len(eps) != 2 {
		t.Fatalf("expected 2 strm episodes, got %d", len(eps))
	}
	if eps[0].ExtName != "STRM" || len(eps[0].Subtitles) != 1 {
		t.Fatalf("unexpected strm episode: %+v", eps[0])
	}

	gotHTTP, err := ResolveSTRMTarget(strmHTTP)
	if err != nil || gotHTTP != "https://alist.example.com/d/anime/ep01.mkv?sign=abc" {
		t.Fatalf("unexpected resolved http strm: %q (err=%v)", gotHTTP, err)
	}

	gotRel, err := ResolveSTRMTarget(strmRel)
	wantRel := filepath.Clean(filepath.Join(seriesDir, "media", "ep02.mkv"))
	if err != nil || gotRel != wantRel {
		t.Fatalf("expected %q, got %q (err=%v)", wantRel, gotRel, err)
	}
}

func TestScanDirs_AbortsOnInaccessibleRoot(t *testing.T) {
	validRoot := t.TempDir()
	missingRoot := filepath.Join(t.TempDir(), "unmounted-nas")
	if _, err := ScanDirs("src-missing", []string{validRoot, missingRoot}, nil); err == nil {
		t.Fatalf("expected error when any root dir is inaccessible, got nil")
	}
}

// 验证部分目录可正常读取时，损坏的作品元数据仍阻止全量替换。
func TestScanDirsRejectsPartialMetadata(t *testing.T) {
	good, bad := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(good, "movie.nfo"), "<movie><title>ok</title></movie>")
	mustWrite(t, filepath.Join(good, "movie.mp4"), "video")
	mustWrite(t, filepath.Join(bad, "tvshow.nfo"), "<tvshow>")
	if _, err := ScanDirs("s", []string{good, bad}, nil); err == nil {
		t.Fatal("损坏的 NFO 未阻止扫描")
	}
}
