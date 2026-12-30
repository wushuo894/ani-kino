package local

import (
	"context"
	"errors"
	"github.com/wushuo894/ani-kino/internal/model"

	"os"
	"path/filepath"
	"testing"
)

func TestScanDirsWithContext_SkipsUnscrapedAndParsesSubtitles(t *testing.T) {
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

	res, err := ScanDirsWithContext(context.Background(), "src-1", []string{root}, ScanOptions{}, nil)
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

func TestScanDirsWithContext_SupportsSTRMAndResolveTarget(t *testing.T) {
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

	res, err := ScanDirsWithContext(context.Background(), "src-strm", []string{root}, ScanOptions{}, nil)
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

func TestScanDirsWithContext_AbortsOnInaccessibleRoot(t *testing.T) {
	validRoot := t.TempDir()
	missingRoot := filepath.Join(t.TempDir(), "unmounted-nas")
	if _, err := ScanDirsWithContext(context.Background(), "src-missing", []string{validRoot, missingRoot}, ScanOptions{}, nil); err == nil {
		t.Fatalf("expected error when any root dir is inaccessible, got nil")
	}
}

// 验证部分目录可正常读取时，损坏的作品元数据仍阻止全量替换。
func TestScanDirsRejectsPartialMetadata(t *testing.T) {
	good, bad := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(good, "movie.nfo"), "<movie><title>ok</title></movie>")
	mustWrite(t, filepath.Join(good, "movie.mp4"), "video")
	mustWrite(t, filepath.Join(bad, "tvshow.nfo"), "<tvshow>")
	if _, err := ScanDirsWithContext(context.Background(), "s", []string{good, bad}, ScanOptions{}, nil); err == nil {
		t.Fatal("损坏的 NFO 未阻止扫描")
	}
}

// 验证存在 tvshow.nfo 时，字幕组风格命名（- 01 / - 02 / - 03）也能正确提取各自集数，不会全被归为第 1 集多版本。
func TestScanDirsWithContext_FansubEpisodesWithTVShowNFO(t *testing.T) {
	root := t.TempDir()
	showDir := filepath.Join(root, "药屋少女的呢喃")
	_ = os.MkdirAll(filepath.Join(showDir, "Season 1"), 0o755)
	_ = os.MkdirAll(filepath.Join(showDir, "Season 2"), 0o755)
	mustWrite(t, filepath.Join(showDir, "tvshow.nfo"), "<tvshow><title>药屋少女的呢喃</title></tvshow>")
	mustWrite(t, filepath.Join(showDir, "Season 1", "[Lilith-Raws] 药屋少女的呢喃 - 01 [Baha][WEB-DL][1080p].mp4"), "v1")
	mustWrite(t, filepath.Join(showDir, "Season 1", "[Lilith-Raws] 药屋少女的呢喃 - 02 [Baha][WEB-DL][1080p].mp4"), "v2")
	mustWrite(t, filepath.Join(showDir, "Season 1", "[Lilith-Raws] 药屋少女的呢喃 - 03 [Baha][WEB-DL][1080p].mp4"), "v3")
	mustWrite(t, filepath.Join(showDir, "Season 2", "[ANi] 药屋少女的呢喃 第二季 - 01 [1080P].mp4"), "v4")
	mustWrite(t, filepath.Join(showDir, "Season 2", "[ANi] 药屋少女的呢喃 第二季 - 02 [1080P].mp4"), "v5")

	res, err := ScanDirsWithContext(context.Background(), "src-fansub", []string{root}, ScanOptions{}, nil)
	if err != nil {
		t.Fatalf("ScanDirs failed: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("expected 1 show, got %d", len(res.Items))
	}
	eps := res.Episodes[res.Items[0].ID]
	if len(eps) != 5 {
		t.Fatalf("expected 5 episodes, got %d", len(eps))
	}
	want := [][2]int{{1, 1}, {1, 2}, {1, 3}, {2, 1}, {2, 2}}
	for i, w := range want {
		if eps[i].Season != w[0] || int(eps[i].Episode) != w[1] {
			t.Fatalf("ep[%d] = S%02dE%02.0f (%s), want S%02dE%02d",
				i, eps[i].Season, eps[i].Episode, eps[i].FileName, w[0], w[1])
		}
	}
}

// TestScanDirsCancel 在发现第一部作品后立即取消，不能继续分发后续作品或返回部分索引。
func TestScanDirsCancel(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for file, body := range map[string]string{"movie.nfo": "<movie><title>demo</title></movie>", "movie.mkv": "video"} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	count := 0
	result, err := ScanDirsWithContext(ctx, "s", []string{root}, ScanOptions{OnItemDiscovered: func(model.MediaItem, []model.EpisodeItem) { count++; cancel() }}, nil)
	if !errors.Is(err, context.Canceled) || result != nil || count != 1 {
		t.Fatalf("取消后回调次数=%d，结果=%v，错误=%v", count, result, err)
	}
}
