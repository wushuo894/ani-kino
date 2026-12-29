package model

import (
	"encoding/base64"
	"net"
	"net/url"
	"path"
	"strings"
)

const (
	// HistoryTMDBImagePrefix 表示可在接收端重新生成缓存地址的 TMDB 图片名。
	HistoryTMDBImagePrefix = "/stream/history-tmdb/"
	// HistoryRemoteImagePath 表示使用接收端图片代理的远端图片引用。
	HistoryRemoteImagePath = "/stream/remote-image"
)

// PortableHistoryImageURL 将历史图片地址转成同步引用，省略本机端口和不可恢复的文件路径。
func PortableHistoryImageURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	if isRemoteHistoryImageURL(u) {
		return u.String()
	}
	relative := u.Scheme == "" && u.Host == "" && strings.HasPrefix(u.Path, "/")
	loopback := (u.Scheme == "http" || u.Scheme == "https") && isLocalHistoryImageHost(u.Hostname())
	// 只有应用生成的代理引用和可回源的 TMDB 缓存名可以脱离原设备使用。
	switch {
	case relative && strings.HasPrefix(u.Path, HistoryTMDBImagePrefix):
		return historyTMDBImageRef(strings.TrimPrefix(u.Path, HistoryTMDBImagePrefix))
	case (relative || loopback) && u.Path == HistoryRemoteImagePath:
		q := u.Query()
		encoded := q.Get("u")
		target, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			return ""
		}
		remote, err := url.Parse(string(target))
		if err != nil || !isRemoteHistoryImageURL(remote) {
			return ""
		}
		params := url.Values{"src": {q.Get("src")}, "u": {encoded}}
		return HistoryRemoteImagePath + "?" + params.Encode()
	case loopback && u.Path == "/stream/file":
		decoded, err := base64.RawURLEncoding.DecodeString(u.Query().Get("p"))
		if err != nil {
			return ""
		}
		normalized := strings.ReplaceAll(string(decoded), "\\", "/")
		if path.Base(path.Dir(normalized)) == "tmdb" {
			return historyTMDBImageRef(path.Base(normalized))
		}
	}
	return ""
}

// historyTMDBImageRef 仅保留 TMDB 缓存文件名，拒绝目录和路径分隔符。
func historyTMDBImageRef(name string) string {
	size, file, ok := strings.Cut(name, "_")
	if !ok || file == "" || strings.Contains(file, "..") {
		return ""
	}
	switch size {
	case "w92", "w154", "w185", "w300", "w342", "w500", "w780", "w1280", "original":
	default:
		return ""
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-", r)) {
			return ""
		}
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".avif":
		return HistoryTMDBImagePrefix + name
	}
	return ""
}

// isRemoteHistoryImageURL 判断地址是否可作为远端 HTTP 图片直接使用。
func isRemoteHistoryImageURL(u *url.URL) bool {
	host := u.Hostname()
	return (u.Scheme == "http" || u.Scheme == "https") && host != "" && !isLocalHistoryImageHost(host)
}

// isLocalHistoryImageHost 识别本机回环和未指定的监听地址。
func isLocalHistoryImageHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}
