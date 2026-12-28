package player

import "testing"

// 覆盖硬件表面的实际位深，以及 PQ 与 HDR10 标签误判的回归。
func TestFormatColorInfo(t *testing.T) {
	tests := []struct {
		name, format, hwFormat, primaries, gamma, want string
	}{
		{"VideoToolbox PQ", "videotoolbox", "p010le", "bt.2020", "pq", "10-bit · BT.2020 · PQ (HDR)"},
		{"unknown hardware depth", "videotoolbox", "", "bt.2020", "pq", "BT.2020 · PQ (HDR)"},
		{"16-bit hardware format", "d3d11", "p016le", "bt.2020", "hlg", "16-bit · BT.2020 · HLG (HDR)"},
		{"8-bit SDR", "yuv420p", "", "bt.709", "bt.1886", "8-bit · BT.709 · SDR"},
		{"12-bit software format", "yuv444p12le", "", "display-p3", "smpte-st-2084", "12-bit · Display P3 · PQ (HDR)"},
		{"unknown fields", "opaque", "(null)", "unknown", "unknown", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatColorInfo(tt.format, tt.hwFormat, tt.primaries, tt.gamma)
			if got != tt.want {
				t.Fatalf("formatColorInfo() = %q, want %q", got, tt.want)
			}
		})
	}
}
