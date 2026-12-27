package netproxy

import "testing"

// TestParseContentRange 覆盖下载与预读共用的区间边界。
func TestParseContentRange(t *testing.T) {
	start, end, total, ok := ParseContentRange(" Bytes  10-19/20 ")
	if !ok || start != 10 || end != 19 || total != 20 {
		t.Fatalf("unexpected range: %d-%d/%d (%t)", start, end, total, ok)
	}
	for _, header := range []string{
		"bytes */20", "bytes 0-19/*", "bytes 10-20/20", "bytes 10-9/20", "items 0-10/20",
	} {
		if _, _, _, ok := ParseContentRange(header); ok {
			t.Errorf("accepted invalid range: %q", header)
		}
	}
}
