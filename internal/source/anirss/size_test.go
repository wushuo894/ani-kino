package anirss

import "testing"

func TestParseFormattedSize(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"512 B", 512},
		{"10 KB", 10 * 1024},
		{"352.5 MB", int64(352.5 * 1024 * 1024)},
		{"1.5 GiB", int64(1.5 * 1024 * 1024 * 1024)},
		{"2GB", 2 * 1024 * 1024 * 1024},
		{"", 0},
		{"invalid", 0},
	}
	for _, tc := range cases {
		if got := parseFormattedSize(tc.in); got != tc.want {
			t.Fatalf("parseFormattedSize(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
