package main

import (
	_ "embed"
	"log"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/plugins/updater"
)

//go:embed resources/icon.png
var appIconPNG []byte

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
	mygo.Use(updater.New(updater.Options{
		Icon: appIconPNG,
	}))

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

	mygo.App.WhenReady(func() {
		opts := mygo.WindowOptions{
			Title:           "AniKino",
			URL:             "/",
			Width:           1280,
			Height:          820,
			MinWidth:        920,
			MinHeight:       620,
			Transparent:     true,
			BackgroundColor: "transparent",
		}
		// 仅 macOS 启用沉浸式标题栏，红绿灯位置与 ani-rss-desktop 保持一致。
		if runtime.GOOS == "darwin" {
			opts.TitleBarStyle = mygo.TitleBarHidden
			opts.TrafficLightPosition = &mygo.Point{X: 18, Y: 18}
		}
		window = mygo.NewWindow(opts)
		if runtime.GOOS != "darwin" && len(appIconPNG) > 0 {
			_ = window.SetIcon(appIconPNG)
		}
		app.SetMainWindow(window)
		window.OnClosed(func() { go app.StopPlayback() })
	})

	err = mygo.App.Run()
	app.Shutdown()
	if err != nil {
		log.Fatal(err)
	}
}
