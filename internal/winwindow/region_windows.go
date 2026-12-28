//go:build windows

package winwindow

import (
	"syscall"
	"unsafe"
)

var (
	user32              = syscall.NewLazyDLL("user32.dll")
	gdi32               = syscall.NewLazyDLL("gdi32.dll")
	procGetWindowRect   = user32.NewProc("GetWindowRect")
	procGetDpiForWindow = user32.NewProc("GetDpiForWindow")
	procSetWindowRgn    = user32.NewProc("SetWindowRgn")
	procCreateRoundRect = gdi32.NewProc("CreateRoundRectRgn")
	procDeleteObject    = gdi32.NewProc("DeleteObject")
)

type rect struct {
	left, top, right, bottom int32
}

// Size 返回包含非客户区在内的窗口尺寸，供 SetWindowRgn 使用。
func Size(hwnd uintptr) (width, height int32) {
	var bounds rect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&bounds))); ok != 0 {
		return bounds.right - bounds.left, bounds.bottom - bounds.top
	}
	return 0, 0
}

// ScaleDIP 将 CSS/窗口逻辑像素按 HWND 所在屏幕的 DPI 转为物理像素。
func ScaleDIP(hwnd uintptr, value int32) int32 {
	if procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi != 0 {
			return (value*int32(dpi) + 48) / 96
		}
	}
	return value
}

// SetRoundedRegion 设置窗口的圆角裁剪。直径为 0 时恢复系统默认的矩形区域。
func SetRoundedRegion(hwnd uintptr, width, height, diameter int32) bool {
	var region uintptr
	if diameter > 0 {
		region, _, _ = procCreateRoundRect.Call(0, 0, uintptr(width), uintptr(height), uintptr(diameter), uintptr(diameter))
		if region == 0 {
			return false
		}
	}
	if ok, _, _ := procSetWindowRgn.Call(hwnd, region, 1); ok != 0 {
		// 成功后区域句柄归系统所有。
		return true
	}
	if region != 0 {
		_, _, _ = procDeleteObject.Call(region)
	}
	return false
}
