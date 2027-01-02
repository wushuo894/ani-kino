package player

import "testing"

// 模拟视频输出驱动的属性，确保 HDR 片源映射到 SDR 或目标缺失时不回退到解码帧。
func TestReadMPVRenderTarget(t *testing.T) {
	for _, tt := range []struct {
		name, gamma, primaries, wantOutput, wantPrimaries string
	}{
		{"tone mapped SDR", "bt.1886", "bt.709", "sdr", "BT.709"},
		{"wide gamut SDR", "srgb", "bt.2020", "sdr", "BT.2020"},
		{"desktop gamma", "gamma2.2", "display-p3", "sdr", "Display P3"},
		{"PQ", "pq", "bt.2020", "hdr-pq", "BT.2020"},
		{"HLG", "HLG", "bt.2020", "hdr-hlg", "BT.2020"},
		{"unspecified primaries", "smpte2084", "auto", "hdr-pq", ""},
		{"HLG alias", "arib-std-b67", "", "hdr-hlg", ""},
		{"linear", "linear", "bt.709", "linear", "BT.709"},
		{"scRGB", "scrgb", "bt.709", "scrgb", "BT.709"},
		{"unknown transfer", "auto", "bt.2020", "unknown", "BT.2020"},
		{"missing transfer", "", "bt.709", "", "BT.709"},
		{"unsupported target", "", "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// 模拟接口中只有渲染目标属性可用，访问片源信息即视为回归。
			api := &libmpvAPI{
				getPropertyString: func(_ uintptr, name string) *byte {
					var value string
					switch name {
					case "video-target-params/gamma":
						value = tt.gamma
					case "video-target-params/primaries":
						value = tt.primaries
					default:
						t.Fatalf("渲染输出不应读取 %s", name)
					}
					if value == "" {
						return nil
					}
					return &append([]byte(value), 0)[0]
				},
				free: func(*byte) {},
			}
			output, primaries := readMPVRenderTarget(api, 1)
			if output != tt.wantOutput || primaries != tt.wantPrimaries {
				t.Fatalf("渲染输出为 (%q, %q)，预期 (%q, %q)", output, primaries, tt.wantOutput, tt.wantPrimaries)
			}
		})
	}
}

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
