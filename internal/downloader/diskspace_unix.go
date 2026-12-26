//go:build unix

package downloader

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// AvailableDiskBytes 返回指定目录（或其最近存在的祖先目录）所在分区的剩余可用字节数。
func AvailableDiskBytes(dir string) (uint64, error) {
	probe := existingAncestor(dir)
	var st unix.Statfs_t
	if err := unix.Statfs(probe, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}

func existingAncestor(dir string) string {
	cur := filepath.Clean(dir)
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur
		}
		cur = parent
	}
}
