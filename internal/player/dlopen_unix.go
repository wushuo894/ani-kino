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
