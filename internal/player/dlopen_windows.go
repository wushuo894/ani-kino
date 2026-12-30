//go:build windows

package player

import "syscall"

func openSharedLib(path string) (uintptr, error) {
	h, err := syscall.LoadLibrary(path)
	return uintptr(h), err
}

// sharedLibSymbol 查找 DLL 导出，缺少符号时返回系统错误。
func sharedLibSymbol(handle uintptr, symbol string) (uintptr, error) {
	return syscall.GetProcAddress(syscall.Handle(handle), symbol)
}

// closeSharedLib 释放本次加载持有的 DLL 引用。
func closeSharedLib(handle uintptr) {
	_ = syscall.FreeLibrary(syscall.Handle(handle))
}
