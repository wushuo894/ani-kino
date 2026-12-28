package app

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const webViewDMABUFEnv = "WEBKIT_DISABLE_DMABUF_RENDERER"

// webViewRendererChoice 读取本机偏好，未保存时保留启动环境和 MyGo 默认行为。
func (a *App) webViewRendererChoice() (string, error) {
	data, err := os.ReadFile(filepath.Join(a.paths.ConfigDir, "webkit-renderer"))
	if os.IsNotExist(err) {
		return "", nil
	}
	return strings.TrimSpace(string(data)), err
}

// GetWebViewHardwareAcceleration 返回下次启动时界面硬件加速的配置状态。
func (a *App) GetWebViewHardwareAcceleration() (bool, error) {
	if runtime.GOOS != "linux" {
		return false, nil
	}
	choice, err := a.webViewRendererChoice()
	return choice == "dmabuf" || (choice != "software" && os.Getenv(webViewDMABUFEnv) == "0"), err
}

// SetWebViewHardwareAcceleration 保存本机偏好，重启应用后生效。
func (a *App) SetWebViewHardwareAcceleration(enabled bool) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	choice := "software\n"
	if enabled {
		choice = "dmabuf\n"
	}
	// 写完再替换旧配置，避免启动过程读到写了一半的值。
	f, err := os.CreateTemp(a.paths.ConfigDir, "webkit-renderer-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.WriteString(choice)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(a.paths.ConfigDir, "webkit-renderer"))
}

// configureWebViewRenderer 在 GTK 初始化前应用显式偏好，优先于继承的会话环境。
func (a *App) configureWebViewRenderer() {
	if runtime.GOOS != "linux" {
		return
	}
	choice, err := a.webViewRendererChoice()
	if err != nil {
		log.Printf("[AniKino] 读取界面硬件加速设置失败：%v", err)
		return
	}
	var value string
	switch choice {
	case "dmabuf":
		value = "0"
	case "software":
		value = "1"
	default:
		return
	}
	if err := os.Setenv(webViewDMABUFEnv, value); err != nil {
		log.Printf("[AniKino] 应用界面硬件加速设置失败：%v", err)
	}
}
