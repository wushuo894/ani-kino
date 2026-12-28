//go:build !windows

package paths

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo"
)

// DesktopDir 使用平台桌面目录，Linux 读取 XDG 用户目录设置。
func DesktopDir() (string, error) {
	return userDir(mygo.PathDesktop)
}

// DownloadsDir 使用平台下载目录，Linux 读取 XDG 用户目录设置。
func DownloadsDir() (string, error) {
	return userDir(mygo.PathDownloads)
}

// userDir 拒绝相对目录，避免 XDG 配置异常时写入当前工作目录。
func userDir(name mygo.PathName) (string, error) {
	dir, err := mygo.App.Path(name)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("系统目录 %s 无效", name)
	}
	return dir, nil
}
