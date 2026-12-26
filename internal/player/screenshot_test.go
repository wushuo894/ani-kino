package player

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestCompositePNGOverlayAndSaveFormats(t *testing.T) {
	// 1. 构造 64x36 深蓝色底图
	base := image.NewRGBA(image.Rect(0, 0, 64, 36))
	for y := 0; y < 36; y++ {
		for x := 0; x < 64; x++ {
			base.SetRGBA(x, y, color.RGBA{R: 10, G: 20, B: 80, A: 255})
		}
	}

	// 2. 构造不同分辨率（32x18）的透明弹幕叠加层：右上角有一块半透明纯红文字区
	ov := image.NewRGBA(image.Rect(0, 0, 32, 18))
	for y := 2; y < 8; y++ {
		for x := 16; x < 28; x++ {
			ov.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	var ovBuf bytes.Buffer
	if err := png.Encode(&ovBuf, ov); err != nil {
		t.Fatalf("encode overlay png: %v", err)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(ovBuf.Bytes())
	decoded := decodeOverlayPNG(dataURL)
	if len(decoded) == 0 {
		t.Fatal("decodeOverlayPNG returned empty")
	}

	if err := compositePNGOverlay(base, decoded); err != nil {
		t.Fatalf("compositePNGOverlay failed: %v", err)
	}

	// 校验叠加区域（映射到 64x36 约为 x=[34..54], y=[6..14]）已变成红色，而未叠加区域（左下角）保持原深蓝色
	redPx := base.RGBAAt(44, 10)
	if redPx.R < 220 || redPx.B > 30 {
		t.Fatalf("expected red overlay pixel at (44,10), got %+v", redPx)
	}
	bgPx := base.RGBAAt(4, 30)
	if bgPx.R != 10 || bgPx.G != 20 || bgPx.B != 80 {
		t.Fatalf("expected untouched base pixel at (4,30), got %+v", bgPx)
	}

	// 3. 验证 PNG / JPG / WebP 三种格式均可正确写出非空文件且文件头符合规范
	dir := t.TempDir()
	cases := []struct {
		ext   string
		magic []byte
	}{
		{"png", []byte{0x89, 'P', 'N', 'G'}},
		{"jpg", []byte{0xff, 0xd8, 0xff}},
		{"webp", []byte{'R', 'I', 'F', 'F'}},
	}
	for _, tc := range cases {
		p := filepath.Join(dir, "shot."+tc.ext)
		if err := saveRGBAImage(p, base, tc.ext); err != nil {
			t.Fatalf("saveRGBAImage(%s) error: %v", tc.ext, err)
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if !bytes.HasPrefix(raw, tc.magic) {
			t.Fatalf("format %s invalid header: %x", tc.ext, raw[:min(8, len(raw))])
		}
	}
}
