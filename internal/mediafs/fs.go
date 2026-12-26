package mediafs

import (
	"context"
	"path"
	"strings"
	"time"
)

// Entry 描述文件系统中的单个文件或目录元信息（屏蔽本地磁盘与 WebDAV/SMB/NFS 差异）。
type Entry struct {
	Name    string
	Path    string
	IsDir   bool
	Size    int64
	ModTime time.Time
}

// FS 定义统一的媒体文件系统接口，供本地目录与 WebDAV / SMB / NFS 复用同一套扫描、解析与刮削逻辑。
type FS interface {
	Scheme() string
	Stat(ctx context.Context, p string) (Entry, error)
	ReadDir(ctx context.Context, dir string) ([]Entry, error)
	ReadFile(ctx context.Context, p string) ([]byte, error)
	WriteFile(ctx context.Context, p string, data []byte) error
	Remove(ctx context.Context, p string) error
	Join(elem ...string) string
	Dir(p string) string
	Base(p string) string
	Clean(p string) string
}

// FormatRemotePath 将远程媒体源路径编码为统一的 URI 标识（例如 webdav://<sourceID>/anime/Frieren）。
func FormatRemotePath(scheme, sourceID, relPath string) string {
	cleanRel := CleanRemoteRelPath(relPath)
	if cleanRel == "/" {
		return scheme + "://" + sourceID + "/"
	}
	return scheme + "://" + sourceID + cleanRel
}

// ParseRemotePath 解析统一远程路径 URI，提取协议、播放源 ID 与规范化相对路径（始终以 / 开头）。
func ParseRemotePath(full string) (scheme, sourceID, relPath string, ok bool) {
	idx := strings.Index(full, "://")
	if idx <= 0 {
		return "", "", "", false
	}
	scheme = strings.ToLower(strings.TrimSpace(full[:idx]))
	switch scheme {
	case "webdav", "openlist", "smb", "nfs":
	default:
		return "", "", "", false
	}
	rest := full[idx+3:]
	slash := strings.IndexByte(rest, '/')
	if slash < 0 {
		if rest == "" {
			return "", "", "", false
		}
		return scheme, rest, "/", true
	}
	sourceID = rest[:slash]
	if sourceID == "" {
		return "", "", "", false
	}
	relPath = CleanRemoteRelPath(rest[slash:])
	return scheme, sourceID, relPath, true
}

// IsRemotePath 判断路径是否属于 WebDAV / SMB / NFS 等远程文件系统 URI。
func IsRemotePath(p string) bool {
	_, _, _, ok := ParseRemotePath(p)
	return ok
}

// CleanRemoteRelPath 将远程路径规范化为以 "/" 开头的 POSIX 路径。
func CleanRemoteRelPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "." {
		return "/"
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	c := path.Clean(s)
	if !strings.HasPrefix(c, "/") {
		c = "/" + c
	}
	return c
}
