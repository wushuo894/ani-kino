package main

import (
	_ "embed"
	"log"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"

	"github.com/wushuo894/ani-kino/internal/model"
)

//go:embed resources/icon.png
var appIconPNG []byte

// deepLinkEvent 向前端广播 anikino:// 自定义协议唤起事件。
var deepLinkEvent = mygo.NewEvent[model.DeepLinkAction]("deeplink")

// scanProgressEvent 向前端实时推送全页面可见的扫描与刮削进度。
var scanProgressEvent = mygo.NewEvent[model.ScanProgress]("scanProgress")

// webdavSyncEvent 在后台 WebDAV 自动拉取合并完成后通知前端静默刷新数据。
var webdavSyncEvent = mygo.NewEvent[model.WebDAVSyncResult]("webdavSync")

func main() {
	// 支持 `go tool mygo generate` 自动生成前端 src/mygo.ts 强类型绑定。
	if os.Getenv("MYGO_GENERATE") != "" {
		mygo.Bind(&App{})
		if err := mygo.App.Run(); err != nil {
			log.Fatal(err)
		}
		return
	}

	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.SetLanguages("zh-Hans")

	app, err := newApp()
	if err != nil {
		mygo.App.WhenReady(func() {
			_, _ = mygo.Dialog.Message(mygo.MessageOptions{
				Title:   "AniKino 初始化失败",
				Message: err.Error(),
			})
			mygo.App.Quit()
		})
		if err := mygo.App.Run(); err != nil {
			log.Fatal(err)
		}
		return
	}
	mygo.Bind(app)

	// 注册 anikino:// 自定义协议，支持从 ANI-RSS 或浏览器一键唤起播放
	if err := mygo.App.RegisterURLScheme("anikino"); err != nil {
		log.Printf("[AniKino] 注册 anikino:// 协议失败：%v", err)
	}
	mygo.App.OnOpenURL(func(rawURL string) {
		app.HandleDeepLink(rawURL)
	})
	mygo.App.OnOpenFile(func(path string) {
		app.HandleOpenFiles([]string{path})
	})

	var window *mygo.Window
	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		if window != nil {
			window.Show()
			window.Focus()
		}
	})
	mygo.App.OnActivate(func(visible bool) {
		if !visible && window != nil {
			window.Show()
			window.Focus()
		}
	})
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e != nil && e.SessionEnding {
			app.forceQuitting.Store(true)
			return
		}
		if !app.confirmQuitIfScraping() && e != nil {
			e.PreventDefault()
		}
	})

	mygo.App.WhenReady(func() {
		winW, winH := 1280, 820
		winX, winY := -1, -1
		if cfg, err := app.GetSettings(); err == nil && cfg.RememberWindowBounds {
			if cfg.WindowWidth >= 920 && cfg.WindowWidth <= 4096 {
				winW = cfg.WindowWidth
			}
			if cfg.WindowHeight >= 620 && cfg.WindowHeight <= 2560 {
				winH = cfg.WindowHeight
			}
			if cfg.WindowX >= 0 && cfg.WindowY >= 0 {
				winX, winY = cfg.WindowX, cfg.WindowY
			}
		}

		opts := mygo.WindowOptions{
			Title:           "AniKino",
			URL:             "/",
			Width:           winW,
			Height:          winH,
			MinWidth:        920,
			MinHeight:       620,
			Transparent:     true,
			BackgroundColor: "transparent",
		}
		// macOS、Windows 与 Linux 均启用沉浸式无标题栏；
		// Win11 使用 TitleBarHidden + HideWindowButtons 保留原生圆角阴影；
		// Win10 改用 Frameless + DisableShadow 触发 MyGo plainTransparentFrame（DWMNCRP_DISABLED），彻底消除 Win10 非客户区白边并配合前端抗锯齿圆角；
		// Linux 使用 Frameless（配合 Transparent: true 在 X11 隐藏装饰，并在 KWin/COSMIC/Sway 等 Wayland 合成器下触发 announceCSD 避免强行绘制系统标题栏）。
		if runtime.GOOS == "darwin" {
			opts.TitleBarStyle = mygo.TitleBarHidden
			opts.TrafficLightPosition = &mygo.Point{X: 18, Y: 18}
		} else if runtime.GOOS == "windows" {
			if isWindows11OrLater() {
				opts.TitleBarStyle = mygo.TitleBarHidden
				opts.HideWindowButtons = true
			} else {
				opts.Frameless = true
				opts.DisableShadow = true
			}
		} else if runtime.GOOS == "linux" {
			opts.Frameless = true
		}
		window = mygo.NewWindow(opts)
		if winX >= 0 && winY >= 0 {
			window.SetPosition(winX, winY)
		}
		if runtime.GOOS != "darwin" && len(appIconPNG) > 0 {
			_ = window.SetIcon(appIconPNG)
		}
		app.SetMainWindow(window)
		app.initMacIsland()
		app.initPowerManagement()
		app.startAutoWebDAVSync()
		if cfg, err := app.GetSettings(); err == nil && cfg.EnableTray {
			app.syncTray(true)
		}
		window.OnFileDrop(func(e *mygo.FileDropEvent) {
			if e != nil && len(e.Paths) > 0 {
				app.HandleOpenFiles(e.Paths)
			}
		})
		window.OnClose(func(e *mygo.CloseEvent) {
			w, h := window.Size()
			x, y := window.Position()
			app.SaveWindowBounds(w, h, x, y)
			if app.forceQuitting.Load() {
				return
			}
			if cfg, err := app.GetSettings(); err == nil && cfg.EnableTray && cfg.CloseToTray {
				if e != nil {
					e.PreventDefault()
				}
				window.Hide()
				return
			}
			if !app.confirmQuitIfScraping() {
				if e != nil {
					e.PreventDefault()
				}
			}
		})
		window.OnClosed(func() { go app.StopPlayback() })
	})

	err = mygo.App.Run()
	app.Shutdown()
	if err != nil {
		log.Fatal(err)
	}
}
