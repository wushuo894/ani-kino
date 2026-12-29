//go:build windows

package player

import "syscall"

func openSharedLib(path string) (uintptr, error) {
	h, err := syscall.LoadLibrary(path)
	return uintptr(h), err
}

// verifySharedLibSymbol 真实加载 DLL 并探测核心导出符号，确认动态库完整且可运行。
func verifySharedLibSymbol(path, sym string) error {
	h, err := syscall.LoadLibrary(path)
	if err != nil {
		return err
	}
	defer syscall.FreeLibrary(h)
	_, err = syscall.GetProcAddress(h, sym)
	return err
}
