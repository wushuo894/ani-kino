package app

import (
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestEmbyPlaybackBitrate verifies original-first, explicit caps and strictly lower recovery bitrates.
func TestEmbyPlaybackBitrate(t *testing.T) {
	for _, tt := range []struct {
		name     string
		capMbps  int
		source   int64
		fallback bool
		want     int64
	}{
		{"original preferred", 0, 20_000_000, false, 0},
		{"original below cap", 8, 6_000_000, false, 0},
		{"original above cap", 8, 20_000_000, false, 8_000_000},
		{"unknown bitrate", 4, 0, false, 4_000_000},
		{"recover high bitrate", 0, 40_000_000, true, 6_000_000},
		{"recover low bitrate", 0, 4_000_000, true, 2_000_000},
		{"recover under device cap", 2, 4_000_000, true, 2_000_000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := model.AppSettings{EmbyMaxBitrateMbps: tt.capMbps}
			if got := embyPlaybackBitrate(cfg, model.EpisodeItem{Bitrate: tt.source}, tt.fallback); got != tt.want {
				t.Fatalf("bitrate = %d, want %d", got, tt.want)
			}
		})
	}
}
