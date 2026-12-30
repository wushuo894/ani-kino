package local

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseMediaName_IDsAndYears(t *testing.T) {
	cases := []struct {
		raw       string
		wantTitle string
		wantYear  int
		wantTMDB  int
		wantIMDb  string
		wantBGM   int
	}{
		{
			raw:       "阿凡达 (2009) {tmdb-19995}",
			wantTitle: "阿凡达",
			wantYear:  2009,
			wantTMDB:  19995,
		},
		{
			raw:       "2001太空漫游 (1968) [tmdbid=62]",
			wantTitle: "2001太空漫游",
			wantYear:  1968,
			wantTMDB:  62,
		},
		{
			raw:       "1917 (2019) 2160p Remux {imdb-tt8579674}",
			wantTitle: "1917",
			wantYear:  2019,
			wantIMDb:  "tt8579674",
		},
		{
			raw:       "[Sakurato] 葬送的芙莉莲 (2023) [bgm-400602]",
			wantTitle: "葬送的芙莉莲",
			wantYear:  2023,
			wantBGM:   400602,
		},
	}

	for _, tc := range cases {
		got := ParseMediaName(tc.raw)
		if got.CleanTitle != tc.wantTitle || got.Year != tc.wantYear || got.TMDBID != tc.wantTMDB || got.IMDbID != tc.wantIMDb || got.BangumiID != tc.wantBGM {
			t.Fatalf("ParseMediaName(%q) = %+v, want title=%q year=%d tmdb=%d imdb=%q bgm=%d",
				tc.raw, got, tc.wantTitle, tc.wantYear, tc.wantTMDB, tc.wantIMDb, tc.wantBGM)
		}
	}
}

func TestParseMediaName_SeasonEpisodeAndSpecials(t *testing.T) {
	p1 := ParseMediaName("[LoliHouse] Frieren - S01E05 [1080p HEVC].mkv")
	if !p1.HasSeasonEp || p1.Season != 1 || p1.Episode != 5 {
		t.Fatalf("unexpected S01E05 parse: %+v", p1)
	}

	p2 := ParseMediaName("[Sakurato] 学生会也有洞！ - 11 [1080p][CHS].mkv")
	if !p2.HasSeasonEp || p2.Episode != 11 {
		t.Fatalf("unexpected dash episode parse: %+v", p2)
	}

	p3 := ParseMediaName("Frieren S00E01 OVA.mkv")
	if !p3.HasSeasonEp || p3.Season != 0 || p3.Episode != 1 || !p3.IsSpecial {
		t.Fatalf("unexpected S00E01 special parse: %+v", p3)
	}

	if s, ok := ParseSeasonDirName("Specials"); !ok || s != 0 {
		t.Fatalf("expected Specials -> season 0, got %d %v", s, ok)
	}
	if s, ok := ParseSeasonDirName("Season 02"); !ok || s != 2 {
		t.Fatalf("expected Season 02 -> season 2, got %d %v", s, ok)
	}
}

func TestAreSameMovieMultiVersion(t *testing.T) {
	if !AreSameMovieMultiVersion([]string{
		"Avatar.2009.2160p.HDR.Remux.mkv",
		"Avatar.2009.1080p.BluRay.x265.mkv",
	}) {
		t.Fatalf("expected multi-version movie to be detected")
	}
	if AreSameMovieMultiVersion([]string{
		"Avatar.2009.mkv",
		"Dune.2021.mkv",
	}) {
		t.Fatalf("different movies must not be treated as multi-version")
	}
}

func TestFindSidecarSubtitlesEnhanced_ThreeLevels(t *testing.T) {
	dir := t.TempDir()
	subsDir := filepath.Join(dir, "Subs")
	if err := os.MkdirAll(subsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// L1 同目录前缀
	mustWrite(t, filepath.Join(dir, "Frieren S01E01.chs.ass"), "[Script Info]")
	// L2 Subs 子目录
	mustWrite(t, filepath.Join(subsDir, "Frieren S01E01.eng.srt"), "1")
	// L3 同目录不同命名的同季集字幕
	mustWrite(t, filepath.Join(dir, "[Sakurato] 葬送的芙莉莲 - S01E01.jpsc.ass"), "[Script Info]")

	got := FindSidecarSubtitlesEnhanced(dir, "Frieren S01E01", 1, 1, true)
	if len(got) != 3 {
		t.Fatalf("expected 3 subtitles from L1+L2+L3, got %d: %+v", len(got), got)
	}
}

func TestScanDirsWithContext_GroupingDirsTransparent(t *testing.T) {
	root := t.TempDir()

	// 1. A/阿凡达/阿凡达.mkv（首字母分组目录）
	avatarDir := filepath.Join(root, "A", "阿凡达")
	if err := os.MkdirAll(avatarDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(avatarDir, "阿凡达.mkv"), "movie-a")

	// 2. 2021/阿凡达 (2009)/Avatar.mkv（归档年份分组目录不应覆盖真实上映年份）
	yearGroupDir := filepath.Join(root, "2021", "沙丘 (2021)")
	if err := os.MkdirAll(yearGroupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(yearGroupDir, "Dune.2021.2160p.mkv"), "movie-dune")

	// 3. 2021/ 下直接平铺多部电影文件
	mustWrite(t, filepath.Join(root, "2021", "星际穿越 (2014).mkv"), "movie-interstellar")
	mustWrite(t, filepath.Join(root, "2021", "盗梦空间 (2010).mkv"), "movie-inception")

	// 4. X/某番 (2026)/Season 1/S01E01.mkv（多层分组 + 季目录剧集）
	animeSeason := filepath.Join(root, "X", "学生会也有洞！ (2026)", "Season 1")
	if err := os.MkdirAll(animeSeason, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(animeSeason, "[Sakurato] 学生会也有洞！ S01E01.mkv"), "ep1")
	mustWrite(t, filepath.Join(animeSeason, "[Sakurato] 学生会也有洞！ S01E02.mkv"), "ep2")

	res, err := ScanDirsWithContext(context.Background(), "src-group", []string{root}, ScanOptions{IncludeUnscraped: true}, nil)
	if err != nil {
		t.Fatalf("ScanDirsWithContext failed: %v", err)
	}
	if len(res.Items) != 5 {
		t.Fatalf("expected 5 items (4 movies + 1 series), got %d: %+v", len(res.Items), res.Items)
	}

	byTitle := map[string]string{}
	for _, it := range res.Items {
		byTitle[it.Title] = it.MediaType
	}
	if byTitle["阿凡达"] != "movie" || byTitle["沙丘"] != "movie" || byTitle["星际穿越"] != "movie" || byTitle["盗梦空间"] != "movie" || byTitle["学生会也有洞！"] != "series" {
		t.Fatalf("unexpected grouped scan items: %+v", byTitle)
	}
}
