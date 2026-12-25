//go:build windows

package stream

import (
	"os/exec"
	"syscall"
)

// hideCommandWindow 禁止 Windows GUI 程序启动子进程（如 ffmpeg）时闪烁弹出控制台黑框。
func hideCommandWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
