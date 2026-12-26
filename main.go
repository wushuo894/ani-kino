package main

import (
	_ "embed"
	"log"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"

	"github.com/wushuo894/ani-kino/internal/app"
	"github.com/wushuo894/ani-kino/internal/sysinfo"
)

//go:embed resources/icon.png
var appIconPNG []byte

func main() {
	// 支持 `go tool mygo generate` 自动生成前端 src/mygo.ts 强类型绑定。
	if os.Getenv("MYGO_GENERATE") != "" {
		mygo.Bind(&app.App{})
		if err := mygo.App.Run(); err != nil {
			log.Fatal(err)
		}
		return
	}

	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.SetLanguages("zh-Hans")

	svc, err := app.New(appIconPNG)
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
	mygo.Bind(svc)

	// 注册 anikino:// 自定义协议，支持从 ANI-RSS 或浏览器一键唤起播放
	if err := mygo.App.RegisterURLScheme("anikino"); err != nil {
		log.Printf("[AniKino] 注册 anikino:// 协议失败：%v", err)
	}
	mygo.App.OnOpenURL(func(rawURL string) {
		svc.HandleDeepLink(rawURL)
	})
	mygo.App.OnOpenFile(func(path string) {
		svc.HandleOpenFiles([]string{path})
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
		app.HandleBeforeQuit(svc, e)
	})

	mygo.App.WhenReady(func() {
		// macOS 自定义精简原生菜单栏，移除默认「显示」菜单中的浏览器重载、开发者工具与页面缩放项，并新增「文件 → 打开视频文件…」
		if runtime.GOOS == "darwin" {
			mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
				{Role: mygo.RoleAppMenu},
				{
					Label: "文件",
					Submenu: []*mygo.MenuItem{
						{
							ID:          "open-video-file",
							Label:       "打开视频文件...",
							Accelerator: "CmdOrCtrl+O",
							Click: func(_ *mygo.MenuItem, win *mygo.Window) {
								go func() {
									parent := win
									if parent == nil {
										parent = window
									}
									entries, openErr := mygo.Dialog.Open(mygo.OpenDialogOptions{
										Parent:      parent,
										Title:       "选择要播放的视频文件",
										ButtonLabel: "播放",
										Filters: []mygo.FileFilter{
											{
												Name:       "视频文件",
												Extensions: []string{"mkv", "mp4", "webm", "mov", "avi", "ts", "m2ts", "flv", "m4v", "strm"},
											},
										},
									})
									if openErr != nil || len(entries) == 0 {
										return
									}
									if window != nil {
										window.Show()
										window.Focus()
									}
									svc.HandleOpenFiles(entries)
								}()
							},
						},
						mygo.Separator(),
						{Role: mygo.RoleClose},
					},
				},
				{Role: mygo.RoleEditMenu},
				{
					Label: "显示",
					Submenu: []*mygo.MenuItem{
						{Role: mygo.RoleToggleFullScreen},
					},
				},
				{Role: mygo.RoleWindowMenu},
			}))
		}

		winW, winH := 1280, 820
		winX, winY := -1, -1
		if cfg, err := svc.GetSettings(); err == nil && cfg.RememberWindowBounds {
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
			if sysinfo.IsWindows11OrLater() {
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
		app.InitWindowLifecycle(svc, window)
		window.OnFileDrop(func(e *mygo.FileDropEvent) {
			if e != nil && len(e.Paths) > 0 {
				svc.HandleOpenFiles(e.Paths)
			}
		})
		window.OnClose(func(e *mygo.CloseEvent) {
			app.HandleWindowClose(svc, window, e)
		})
		window.OnClosed(func() { go svc.StopPlayback() })
	})

	err = mygo.App.Run()
	svc.Shutdown()
	if err != nil {
		log.Fatal(err)
	}
}
