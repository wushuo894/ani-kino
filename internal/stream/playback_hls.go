package stream

import (
	"crypto/rand"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const playbackHLSPrefix = "/stream/playback-hls/"

// MountPlaybackHLS 暂时公开单个播放会话的清单和已写完的分片。
func (s *Server) MountPlaybackHLS(dir string) (string, func()) {
	key := rand.Text()
	s.playbackHLSDirs.Store(key, dir)
	return s.baseURL + playbackHLSPrefix + key + "/index.m3u8", func() {
		s.playbackHLSDirs.Delete(key)
	}
}

// handlePlaybackHLS 只提供已注册会话生成的 HLS 资源，包括 AVPlayer 请求的 Range。
func (s *Server) handlePlaybackHLS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	key, name, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, playbackHLSPrefix), "/")
	dir, active := s.playbackHLSDirs.Load(key)
	if !ok || !active || name != filepath.Base(name) {
		http.NotFound(w, r)
		return
	}
	switch {
	case name == "index.m3u8", strings.HasPrefix(name, "stream-") && filepath.Ext(name) == ".m3u8":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		// 每次都发送完整清单，避免一秒内多次更新被 If-Modified-Since 合并。
		content, err := os.ReadFile(filepath.Join(dir.(string), name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(content)
		}
	case name == "init.mp4",
		strings.HasPrefix(name, "init-") && filepath.Ext(name) == ".mp4",
		strings.HasPrefix(name, "part-") && filepath.Ext(name) == ".m4s":
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeFile(w, r, filepath.Join(dir.(string), name))
	default:
		http.NotFound(w, r)
	}
}
