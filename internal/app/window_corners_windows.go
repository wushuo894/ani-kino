//go:build windows

package app

import (
	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/winwindow"
)

type windowCornerRegion struct {
	hwnd                    uintptr
	width, height, diameter int32
}

// windowCornerClip 记录主窗口已应用的 Win32 裁剪区域，只在 UI 线程读写。
type windowCornerClip struct {
	last     windowCornerRegion
	updating bool
}

// sync 以当前 HWND 状态决定裁剪。退出播放器时强制重绘区域，包含始终处于普通窗口的路径。
func (c *windowCornerClip) sync(w *mygo.Window, force bool) {
	// SetWindowRgn 会同步发送窗口位置消息，回调可能在本次更新中重入。
	if c.updating || w.IsDestroyed() || w.IsMinimized() {
		return
	}
	hwnd := w.NativeHandle()
	if hwnd == 0 {
		return
	}

	next := windowCornerRegion{hwnd: hwnd}
	if !w.IsFullScreen() && !w.IsMaximized() {
		next.width, next.height = winwindow.Size(hwnd)
		if next.width <= 0 || next.height <= 0 {
			return
		}
		// 裁剪整个 HWND，WebView 和非客户区都受同一边界约束。
		next.diameter = winwindow.ScaleDIP(hwnd, 20)
	}
	if !force && c.last == next {
		return
	}
	c.updating = true
	if winwindow.SetRoundedRegion(hwnd, next.width, next.height, next.diameter) {
		c.last = next
	}
	c.updating = false
}
