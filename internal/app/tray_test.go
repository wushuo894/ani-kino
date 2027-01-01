package app

import (
	"bytes"
	"image/png"
	"os"
	"testing"
)

// TestTrayClickHandlers 验证各平台的点击分工，避免 Windows 右键菜单重复弹出。
func TestTrayClickHandlers(t *testing.T) {
	for _, tt := range []struct {
		goos        string
		showOnLeft  bool
		menuOnRight bool
	}{
		{goos: "windows", showOnLeft: true},
		{goos: "linux", showOnLeft: true, menuOnRight: true},
		{goos: "darwin"},
	} {
		t.Run(tt.goos, func(t *testing.T) {
			var shown, menus int
			left, right := trayClickHandlers(tt.goos, func() { shown++ }, func() { menus++ })
			if (left != nil) != tt.showOnLeft || (right != nil) != tt.menuOnRight {
				t.Fatalf("托盘回调注册异常：左键=%t，右键=%t", left != nil, right != nil)
			}
			if left != nil {
				left()
				if shown != 1 || menus != 0 {
					t.Fatal("左键应只唤起一次主窗口")
				}
			}
			if right != nil {
				right()
				if shown != 1 || menus != 1 {
					t.Fatal("右键应只弹出一次菜单")
				}
			}
		})
	}
}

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
