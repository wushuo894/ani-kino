package downloader

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveSavePath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "downloads")

	t.Run("默认电影模板带年份与非法字符清洗", func(t *testing.T) {
		got, err := ResolveSavePath(root, "${title} (${year})/${filename}", true, TemplateVars{
			Title:    "沙丘: 第二部 / Dune",
			Year:     2024,
			FileName: "Dune.Part.Two.2160p.DV.mkv",
		})
		if err != nil {
			t.Fatalf("意外错误: %v", err)
		}
		want := filepath.Join(root, "沙丘_ 第二部 _ Dune (2024)", "Dune.Part.Two.2160p.DV.mkv")
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("无年份时自动清理空括号", func(t *testing.T) {
		got, err := ResolveSavePath(root, "${title} (${year})/${title}.${ext}", true, TemplateVars{
			Title: "铃芽之旅",
			Year:  0,
			Ext:   "mp4",
		})
		if err != nil {
			t.Fatalf("意外错误: %v", err)
		}
		want := filepath.Join(root, "铃芽之旅", "铃芽之旅.mp4")
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("剧集自定义模板含季集补零与画质标签", func(t *testing.T) {
		got, err := ResolveSavePath(root, "${source}/${title}/Season ${season00}/S${season00}E${episode00} - ${episodeTitle} [${resolution} ${videoRange}]", false, TemplateVars{
			Source:       "NAS Emby",
			Title:        "葬送的芙莉莲",
			Season:       1,
			Episode:      3,
			EpisodeTitle: "杀人魔法",
			Resolution:   "4K",
			VideoRange:   "HDR10",
			Ext:          "mkv",
		})
		if err != nil {
			t.Fatalf("意外错误: %v", err)
		}
		want := filepath.Join(root, "NAS Emby", "葬送的芙莉莲", "Season 01", "S01E03 - 杀人魔法 [4K HDR10].mkv")
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("阻止路径穿越", func(t *testing.T) {
		got, err := ResolveSavePath(root, "../../etc/${title}/${filename}", true, TemplateVars{
			Title:    "../secret",
			FileName: "test.mkv",
		})
		if err != nil {
			t.Fatalf("清洗后应落在根目录内，不报错: %v", err)
		}
		rel, err := filepath.Rel(root, got)
		if err != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("路径穿越未拦截: got=%q root=%q", got, root)
		}
	})
}

func TestTitleInitialAndDefaultTemplates(t *testing.T) {
	cases := []struct {
		title string
		want  string
	}{
		{"葬送的芙莉莲", "Z"},
		{"沙丘2", "S"},
		{"進擊的巨人", "J"},
		{"Dune: Part Two", "D"},
		{"anime", "A"},
		{"86 -不存在的战区-", "#"},
		{"「铃芽之旅」", "L"},
	}
	for _, tc := range cases {
		if got := TitleInitial(tc.title); got != tc.want {
			t.Fatalf("TitleInitial(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}

	root := filepath.Join(t.TempDir(), "downloads")
	gotSeries, err := ResolveSavePath(root, "", false, TemplateVars{
		Title:    "葬送的芙莉莲",
		Year:     2023,
		Season:   1,
		Episode:  1,
		FileName: "Frieren.S01E01.mkv",
	})
	if err != nil {
		t.Fatalf("默认剧集模板解析失败: %v", err)
	}
	wantSeries := filepath.Join(root, "Z", "葬送的芙莉莲 (2023)", "Season 01", "Frieren.S01E01.mkv")
	if gotSeries != wantSeries {
		t.Fatalf("got %q, want %q", gotSeries, wantSeries)
	}
}
