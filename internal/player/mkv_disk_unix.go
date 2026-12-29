//go:build !windows

package player

import "syscall"

// queryDiskFreeBytes 返回指定目录所在卷的当前可用字节数；查询失败时返回 0（表示未知）。
func queryDiskFreeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
