package local

import "testing"

func TestParseMediaNameMultiEpisode(t *testing.T) {
	cases := []struct {
		name       string
		wantSeason int
		wantEp     float64
		wantEnd    float64
	}{
		{"Frieren S01E01-E02 1080p.mkv", 1, 1, 2},
		{"Frieren S01E01-02 [1080p].mkv", 1, 1, 2},
		{"Frieren S01E01E02.mkv", 1, 1, 2},
		{"Frieren 1x03-04.mkv", 1, 3, 4},
		{"[Sakurato] 葬送的芙莉莲 - 01-02 [1080p].mkv", -1, 1, 2},
		{"[SubGroup] 番剧名 [05-06][1080p].mkv", -1, 5, 6},
		{"葬送的芙莉莲 第01-02集.mkv", -1, 1, 2},
		{"葬送的芙莉莲 EP07-EP08.mkv", -1, 7, 8},
		// 普通单集不应误判为多集（如后跟年份或分辨率）
		{"Frieren S01E01 2024 1080p.mkv", 1, 1, 0},
		{"[Sakurato] 葬送的芙莉莲 - 01 [1080p].mkv", -1, 1, 0},
	}

	for _, tc := range cases {
		got := ParseMediaName(tc.name)
		if got.Season != tc.wantSeason || got.Episode != tc.wantEp || got.EpisodeEnd != tc.wantEnd {
			t.Fatalf("ParseMediaName(%q) = (S=%d, E=%g, End=%g), want (S=%d, E=%g, End=%g)",
				tc.name, got.Season, got.Episode, got.EpisodeEnd, tc.wantSeason, tc.wantEp, tc.wantEnd)
		}
	}
}
