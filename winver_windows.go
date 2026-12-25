//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

type rtlOSVersionInfoW struct {
	OSVersionInfoSize uint32
	MajorVersion      uint32
	MinorVersion      uint32
	BuildNumber       uint32
	PlatformId        uint32
	CSDVersion        [128]uint16
}

// isWindows11OrLater 通过 ntdll.RtlGetVersion 准确判断是否为 Windows 11 及以上（Build >= 22000），不受清单版本伪装影响。
func isWindows11OrLater() bool {
	ntdll := syscall.NewLazyDLL("ntdll.dll")
	proc := ntdll.NewProc("RtlGetVersion")
	if proc.Find() != nil {
		return false
	}
	var info rtlOSVersionInfoW
	info.OSVersionInfoSize = uint32(unsafe.Sizeof(info))
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&info)))
	return r == 0 && info.BuildNumber >= 22000
}
