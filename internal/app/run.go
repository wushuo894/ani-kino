package app

import (
	"log"
	"os"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"

	"github.com/wushuo894/ani-kino/internal/sysinfo"
)

// Run 启动 AniKino 桌面应用主流程（含单实例锁、协议注册、原生菜单栏与主窗口生命周期管理）。
func Run(iconPNG []byte) error {
	// 支持 `go tool mygo generate` 自动生成前端 src/mygo.ts 强类型绑定。
	if os.Getenv("MYGO_GENERATE") != "" {
		mygo.Bind(&App{})
		return mygo.App.Run()
	}

	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	mygo.App.SetLanguages("zh-Hans")

	svc, err := New(iconPNG)
	if err != nil {
		mygo.App.WhenReady(func() {
			_, _ = mygo.Dialog.Message(mygo.MessageOptions{
				Title:   "AniKino 初始化失败",
				Message: err.Error(),
			})
			mygo.App.Quit()
		})
		return mygo.App.Run()
	}
	svc.configureWebViewRenderer()
	mygo.Bind(svc)

	// 注册 anikino:// 自定义协议，支持从 ANI-RSS 或浏览器一键唤起播放
	if err := mygo.App.RegisterURLScheme("anikino"); err != nil {
		log.Printf("[AniKino] 注册 anikino:// 协议失败：%v", err)
	}
	mygo.App.OnOpenURL(func(rawURL string) {
		svc.handleDeepLink(rawURL)
	})
	mygo.App.OnOpenFile(func(path string) {
		svc.handleOpenFiles([]string{path})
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
	// 退出回调在主线程依次触发，按本次退出请求计时，区分窗口关闭与事件循环停止的耗时。
	var quitStarted time.Time
	logQuitStage := func(stage string) {
		if quitStarted.IsZero() {
			log.Printf("[AniKino][Quit] %s", stage)
			return
		}
		log.Printf("[AniKino][Quit] %s，累计耗时 %d ms", stage, time.Since(quitStarted).Milliseconds())
	}
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		quitStarted = time.Now()
		logQuitStage("开始处理退出请求")
		HandleBeforeQuit(svc, e)
	})
	mygo.App.OnQuitCanceled(func() {
		svc.quitRequested = false
		logQuitStage("退出已取消")
		quitStarted = time.Time{}
	})
	mygo.App.OnWillQuit(func(_ *mygo.QuitEvent) {
		logQuitStage("窗口已关闭，准备停止事件循环")
	})
	mygo.App.OnQuit(func() {
		logQuitStage("进入 MyGo OnQuit 回调")
	})

	mygo.App.WhenReady(func() {
		if runtime.GOOS == "darwin" {
			setupMacMenu(svc, func() *mygo.Window { return window })
		}

		window = createMainWindow(svc, iconPNG)
		InitWindowLifecycle(svc, window)
		window.OnFileDrop(func(e *mygo.FileDropEvent) {
			if e != nil && len(e.Paths) > 0 {
				svc.handleOpenFiles(e.Paths)
			}
		})
		window.OnClose(func(e *mygo.CloseEvent) {
			HandleWindowClose(svc, window, e)
		})
		if !stopsPlaybackBeforeWindowClose() {
			window.OnClosed(func() { go svc.StopPlayback() })
		}
	})

	runErr := mygo.App.Run()
	// MyGo 超时强制退出时也会触发 OnQuit，只有 Run 返回后才会执行应用清理。
	logQuitStage("MyGo App.Run 已返回，开始释放应用资源")
	svc.shutdown()
	return runErr
}

// setupMacMenu 为 macOS 定制精简原生菜单栏（移除浏览器重载/开发者工具/缩放项，新增文件菜单打开视频播放）。
func setupMacMenu(svc *App, getMainWindow func() *mygo.Window) {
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
								parent = getMainWindow()
							}
							entries, openErr := mygo.Dialog.Open(mygo.OpenDialogOptions{
								Parent:      parent,
								Title:       "选择要播放的视频文件",
								ButtonLabel: "播放",
								Filters: []mygo.FileFilter{
									{
										Name:       "视频文件",
										Extensions: []string{"mkv", "mp4", "webm", "mov", "avi", "ts", "m2ts", "flv", "m4v", "strm", "iso"},
									},
								},
							})
							if openErr != nil || len(entries) == 0 {
								return
							}
							if w := getMainWindow(); w != nil {
								w.Show()
								w.Focus()
							}
							svc.handleOpenFiles(entries)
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

// usesWindowsWebViewCorners 对应 Windows 上使用前端圆角的无边框窗口。
func usesWindowsWebViewCorners() bool {
	return runtime.GOOS == "windows" && !sysinfo.IsWindows11OrLater()
}

// createMainWindow 按平台规则与持久化几何配置创建主窗口。
func createMainWindow(svc *App, iconPNG []byte) *mygo.Window {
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
		if !usesWindowsWebViewCorners() {
			opts.TitleBarStyle = mygo.TitleBarHidden
			opts.HideWindowButtons = true
		} else {
			opts.Frameless = true
			opts.DisableShadow = true
		}
	} else if runtime.GOOS == "linux" {
		opts.Frameless = true
	}

	w := mygo.NewWindow(opts)
	if winX >= 0 && winY >= 0 {
		w.SetPosition(winX, winY)
	}
	if runtime.GOOS != "darwin" && len(iconPNG) > 0 {
		_ = w.SetIcon(iconPNG)
	}
	return w
}
