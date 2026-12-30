//go:build !windows

package player

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ebitengine/purego"
)

func openSharedLib(path string) (uintptr, error) {
	h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil && runtime.GOOS == "darwin" && (strings.Contains(err.Error(), "@rpath") || strings.Contains(err.Error(), "Library not loaded")) {
		// 兼容此前在无 Xcode CLT 环境下已下载但未写入 @loader_path 的 dylib，原地修补后自动重试。
		finalizeDarwinDylibs(filepath.Dir(path))
		return purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	}
	return h, err
}

// sharedLibSymbol 查找动态库导出，缺少符号时返回加载器错误。
func sharedLibSymbol(handle uintptr, symbol string) (uintptr, error) {
	return purego.Dlsym(handle, symbol)
}

// closeSharedLib 释放本次加载持有的动态库引用。
func closeSharedLib(handle uintptr) {
	_ = purego.Dlclose(handle)
}
