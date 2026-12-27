package app

import (
	"bytes"
	"image/png"
	"os"
	"testing"
)

func TestMacTemplateTrayIconPNG(t *testing.T) {
	if len(appIconPNG) == 0 {
		iconBytes, err := os.ReadFile("../../resources/icon.png")
		if err != nil {
			t.Fatalf("读取测试图标失败: %v", err)
		}
		appIconPNG = iconBytes
	}
	raw := getMacTemplateTrayIconPNG()
	if len(raw) == 0 {
		t.Fatalf("未生成 macOS 模板托盘图标")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("解析模板托盘 PNG 失败: %v", err)
	}
	b := img.Bounds()
	if b.Dy() != 36 || b.Dx() < 36 || b.Dx() > 64 {
		t.Fatalf("模板托盘图标尺寸异常: %dx%d", b.Dx(), b.Dy())
	}
	var transparent, opaque int
	topY, botY := b.Max.Y, b.Min.Y-1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a == 0 {
				transparent++
			} else if a > 0x8000 {
				opaque++
				if y < topY {
					topY = y
				}
				if y > botY {
					botY = y
				}
			}
		}
	}
	t.Logf("mac tray icon: %dx%d, opaque Y range: %d..%d (height=%d)", b.Dx(), b.Dy(), topY, botY, botY-topY+1)
	if botY-topY+1 < 28 {
		t.Fatalf("模板图标前景垂直高度过小（可能受外圈高光干扰）: height=%d", botY-topY+1)
	}
	if transparent == 0 || opaque == 0 {
		t.Fatalf("模板图标应同时包含透明底与前景剪影: transparent=%d opaque=%d", transparent, opaque)
	}
}
