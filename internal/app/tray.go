package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"log"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

var (
	trayIconOnce     sync.Once
	trayIconBytes    []byte
	macTrayIconOnce  sync.Once
	macTrayIconBytes []byte
)

// getMacTemplateTrayIconPNG 从应用图标中提取像素猫主体剪影并按固定高度 36px（18pt@2x）等比裁剪缩放，
// 配合 mygo 按高度 18pt 等比渲染与 IconIsTemplate: true，避免横版猫头被正方形画布压扁显得偏小。
func getMacTemplateTrayIconPNG() []byte {
	macTrayIconOnce.Do(func() {
		if len(appIconPNG) == 0 {
			return
		}
		img, err := png.Decode(bytes.NewReader(appIconPNG))
		if err != nil {
			macTrayIconBytes = getTrayIconPNG()
			return
		}
		sb := img.Bounds()
		sw, sh := sb.Dx(), sb.Dy()
		mask := image.NewNRGBA(image.Rect(0, 0, sw, sh))
		minX, minY, maxX, maxY := sw, sh, -1, -1

		// 排除圆角底板外圈（上下各 14%、左右各 8%）的顶部反光白边，仅提取居中猫头与胡须主体
		marginX := sw * 8 / 100
		marginY := sh * 14 / 100
		for y := marginY; y < sh-marginY; y++ {
			for x := marginX; x < sw-marginX; x++ {
				c := color.NRGBAModel.Convert(img.At(sb.Min.X+x, sb.Min.Y+y)).(color.NRGBA)
				if c.A < 32 {
					continue
				}
				r, g, b := int(c.R), int(c.G), int(c.B)
				maxC := max(r, max(g, b))
				minC := min(r, min(g, b))
				var alpha uint8
				// 1. 纯白猫头、胡须与镜片高光（低饱和度过滤蓝紫高光边）
				if r >= 220 && g >= 220 && b >= 220 && maxC-minC <= 28 {
					alpha = 255
				} else if r >= 200 && g >= 110 && g <= 210 && b >= 145 && r-g >= 20 && b-g >= 10 {
					// 2. 粉色内耳与鼻子：半透明保留层次，不与猫脸糊成一块
					alpha = 115
				}
				if alpha > 0 {
					mask.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: alpha})
					if x < minX {
						minX = x
					}
					if y < minY {
						minY = y
					}
					if x > maxX {
						maxX = x
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}

		if maxX <= minX || maxY <= minY {
			macTrayIconBytes = getTrayIconPNG()
			return
		}

		cropped := mask.SubImage(image.Rect(minX, minY, maxX+1, maxY+1))
		// mygo 在 macOS 上固定按高度 18pt 等比绘制状态栏图标，因此画布高度固定为 36px（@2x）且垂直零留白，
		// 宽度随猫头实际比例自然展开，使视觉高度与系统及其他菜单栏图标完全齐平。
		const canvasH = 36
		const padY = 3
		const padX = 2
		cw, ch := maxX-minX+1, maxY-minY+1
		dstH := canvasH - padY*2
		dstW := max(1, (cw*dstH+ch/2)/ch)
		canvasW := max(canvasH, dstW+padX*2)

		scaled := resizeNRGBABilinear(cropped, dstW, dstH)
		canvas := image.NewNRGBA(image.Rect(0, 0, canvasW, canvasH))
		offX := (canvasW - dstW) / 2
		offY := (canvasH - dstH) / 2
		for y := 0; y < dstH; y++ {
			for x := 0; x < dstW; x++ {
				canvas.SetNRGBA(offX+x, offY+y, scaled.NRGBAAt(x, y))
			}
		}

		var buf bytes.Buffer
		if err := png.Encode(&buf, canvas); err != nil {
			macTrayIconBytes = getTrayIconPNG()
			return
		}
		macTrayIconBytes = buf.Bytes()
	})
	return macTrayIconBytes
}

// getTrayIconPNG 返回适配系统菜单栏/托盘的 32x32 PNG 图标（按需双线性缩放并缓存）。
func getTrayIconPNG() []byte {
	trayIconOnce.Do(func() {
		if len(appIconPNG) == 0 {
			return
		}
		img, err := png.Decode(bytes.NewReader(appIconPNG))
		if err != nil {
			trayIconBytes = appIconPNG
			return
		}
		resized := resizeNRGBABilinear(img, 32, 32)
		var buf bytes.Buffer
		if err := png.Encode(&buf, resized); err != nil {
			trayIconBytes = appIconPNG
			return
		}
		trayIconBytes = buf.Bytes()
	})
	return trayIconBytes
}

func resizeNRGBABilinear(src image.Image, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if sw <= 0 || sh <= 0 {
		return dst
	}
	scaleX := float64(sw) / float64(dstW)
	scaleY := float64(sh) / float64(dstH)
	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*scaleY - 0.5
		y0 := int(sy)
		if sy < 0 {
			y0 = 0
		}
		y1 := y0 + 1
		if y1 >= sh {
			y1 = sh - 1
		}
		fy := sy - float64(y0)
		if fy < 0 {
			fy = 0
		}
		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*scaleX - 0.5
			x0 := int(sx)
			if sx < 0 {
				x0 = 0
			}
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			fx := sx - float64(x0)
			if fx < 0 {
				fx = 0
			}
			c00 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y1)).(color.NRGBA)
			blend := func(a, b, c, d uint8) uint8 {
				top := float64(a)*(1-fx) + float64(b)*fx
				bot := float64(c)*(1-fx) + float64(d)*fx
				v := top*(1-fy) + bot*fy + 0.5
				if v < 0 {
					return 0
				}
				if v > 255 {
					return 255
				}
				return uint8(v)
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: blend(c00.R, c10.R, c01.R, c11.R),
				G: blend(c00.G, c10.G, c01.G, c11.G),
				B: blend(c00.B, c10.B, c01.B, c11.B),
				A: blend(c00.A, c10.A, c01.A, c11.A),
			})
		}
	}
	return dst
}

// showMainWindow 唤起并聚焦主窗口（供托盘点击或托盘菜单调用）。
func (a *App) showMainWindow() {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		w.Show()
		w.Focus()
	}
}

// trayClickHandlers 按平台选择需要应用处理的托盘点击，nil 表示交给系统或 MyGo。
func trayClickHandlers(goos string, showWindow, popUpMenu func()) (left, right func()) {
	switch goos {
	case "darwin":
		return nil, nil
	case "windows":
		// MyGo 在右键回调结束后会自动弹出 TrayOptions.Menu，手动弹出会让菜单再次打开。
		return showWindow, nil
	default:
		return showWindow, popUpMenu
	}
}

// syncTray 根据设置实时创建或销毁系统托盘图标与菜单，无需重启生效。
func (a *App) syncTray(enabled bool) {
	a.trayMu.Lock()
	defer a.trayMu.Unlock()

	if !enabled {
		if a.tray != nil {
			a.tray.Destroy()
			a.tray = nil
		}
		return
	}
	if a.tray != nil {
		return
	}
	if !mygo.App.IsReady() {
		return
	}

	menu := mygo.NewMenu([]*mygo.MenuItem{
		{
			ID:    "tray-show",
			Label: "显示主窗口",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.showMainWindow()
			},
		},
		mygo.Separator(),
		{
			ID:    "tray-quit",
			Label: "退出 AniKino",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.requestQuitFromTray()
			},
		},
	})

	iconBytes := getTrayIconPNG()
	isTemplate := false
	if runtime.GOOS == "darwin" {
		iconBytes = getMacTemplateTrayIconPNG()
		isTemplate = true
	}
	opts := mygo.TrayOptions{
		ID:             "anikino-tray",
		Icon:           iconBytes,
		IconIsTemplate: isTemplate,
		ToolTip:        "AniKino",
		Menu:           menu,
	}
	t, err := mygo.NewTray(opts)
	if err != nil {
		log.Printf("[AniKino] 创建系统托盘失败：%v", err)
		return
	}
	left, right := trayClickHandlers(runtime.GOOS, a.showMainWindow, t.PopUpMenu)
	if left != nil {
		t.OnClick(left)
	}
	if right != nil {
		t.OnRightClick(right)
	}
	a.tray = t
}

// hasActiveScans 判断当前是否存在正在执行的媒体库扫描或刮削任务，并返回状态摘要。
func (a *App) hasActiveScans() (bool, string) {
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	for _, prog := range a.scanProgress {
		if prog.Running {
			msg := strings.TrimSpace(prog.Message)
			if msg == "" {
				msg = "正在扫描与刮削媒体库..."
			}
			return true, msg
		}
	}
	return false, ""
}

// confirmQuitIfScraping 检查当前是否正在刮削；若正在刮削则异步弹出原生二次确认框并返回 false 拦截本次直接退出。
func (a *App) confirmQuitIfScraping() bool {
	if a.forceQuitting.Load() {
		return true
	}
	running, statusMsg := a.hasActiveScans()
	if !running {
		return true
	}
	if !a.quitPrompting.CompareAndSwap(false, true) {
		return false
	}
	a.winMu.RLock()
	parent := a.mainWin
	a.winMu.RUnlock()
	go func() {
		defer a.quitPrompting.Store(false)
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:             parent,
			Title:              "正在刮削媒体库",
			Message:            "当前仍有扫描或刮削任务正在运行，确定要退出 AniKino 吗？",
			Detail:             statusMsg + "\n\n退出后未完成的刮削任务将中断，但已保存的数据不会丢失。",
			Buttons:            []string{"继续运行", "仍然退出"},
			DefaultButton:      0,
			CancelButton:       0,
			DestructiveButtons: []int{1},
		})
		if err == nil && res.Button == 1 {
			a.forceQuitting.Store(true)
			mygo.App.Quit()
		}
	}()
	return false
}

// requestQuitFromTray 从系统托盘菜单发起退出，同样受刮削中二次确认保护。
func (a *App) requestQuitFromTray() {
	log.Println("[AniKino][Quit] 收到托盘退出请求")
	if !a.confirmQuitIfScraping() {
		return
	}
	a.forceQuitting.Store(true)
	mygo.App.Quit()
}
