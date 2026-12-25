package stream

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source/emby"
	"github.com/wushuo894/ani-kino/internal/store"
)

// Server 提供本地回环 HTTP Range 视频流、本地文件与远端图片磁盘缓存代理服务。
type Server struct {
	store    *store.Store
	cacheDir string
	ln       net.Listener
	httpSrv  *http.Server
	baseURL  string

	proxyMu       sync.RWMutex
	proxySessions map[string]*rangeProxySession
}

// Start 启动本地回环流媒体与图片缓存 HTTP 服务。
func Start(st *store.Store, cacheDir string) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	_ = os.MkdirAll(cacheDir, 0o700)
	s := &Server{
		store:    st,
		cacheDir: cacheDir,
		ln:       ln,
		baseURL:  "http://" + ln.Addr().String(),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/stream/video/", s.handleVideo)
	mux.HandleFunc("/stream/file", s.handleFile)
	mux.HandleFunc("/stream/remote-image", s.handleRemoteImage)
	mux.HandleFunc("/stream/seek-thumb", s.handleSeekThumb)
	mux.HandleFunc("/stream/proxy-range", s.handleProxyRange)

	s.httpSrv = &http.Server{Handler: withCORS(mux)}
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return s, nil
}

// BaseURL 返回服务根地址（如 http://127.0.0.1:54321）。
func (s *Server) BaseURL() string {
	return s.baseURL
}

// Close 关闭 HTTP 流服务。
func (s *Server) Close() error {
	if s.httpSrv != nil {
		return s.httpSrv.Close()
	}
	return nil
}

// FileURL 将本地文件路径编码为可访问的本地 HTTP URL。
func (s *Server) FileURL(localPath string) string {
	if localPath == "" {
		return ""
	}
	encoded := base64.RawURLEncoding.EncodeToString([]byte(localPath))
	return fmt.Sprintf("%s/stream/file?p=%s", s.baseURL, url.QueryEscape(encoded))
}

// VideoURL 返回按单集 ID 访问的 HTTP Range 视频流 URL。
func (s *Server) VideoURL(episodeID string) string {
	if episodeID == "" {
		return ""
	}
	return fmt.Sprintf("%s/stream/video/%s", s.baseURL, url.PathEscape(episodeID))
}

// SeekThumbURL 返回指定视频在 sec 秒处的进度条预览缩略图代理 URL（按 5 秒网格量化缓存）。
func (s *Server) SeekThumbURL(target string, sec int) string {
	if strings.TrimSpace(target) == "" || sec < 0 {
		return ""
	}
	quantized := (sec / 5) * 5
	encoded := base64.RawURLEncoding.EncodeToString([]byte(target))
	return fmt.Sprintf("%s/stream/seek-thumb?t=%d&p=%s", s.baseURL, quantized, url.QueryEscape(encoded))
}

func (s *Server) handleSeekThumb(w http.ResponseWriter, r *http.Request) {
	secStr := r.URL.Query().Get("t")
	encoded := r.URL.Query().Get("p")
	sec, err := strconv.Atoi(secStr)
	if err != nil || sec < 0 || encoded == "" {
		http.NotFound(w, r)
		return
	}
	rawTarget, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(rawTarget) == 0 {
		http.Error(w, "invalid target", http.StatusBadRequest)
		return
	}
	target := string(rawTarget)
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		http.NotFound(w, r)
		return
	}

	thumbDir := filepath.Join(s.cacheDir, "seek-thumbs")
	_ = os.MkdirAll(thumbDir, 0o700)
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s@%d", target, sec)))
	outPath := filepath.Join(thumbDir, hex.EncodeToString(sum[:12])+".jpg")

	if info, statErr := os.Stat(outPath); statErr == nil && info.Size() > 0 {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		serveLocalFile(w, r, outPath)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	tmpPath := outPath + ".tmp.jpg"
	cmd := exec.CommandContext(ctx, ffmpegBin,
		"-hide_banner", "-loglevel", "error", "-y",
		"-ss", strconv.Itoa(sec),
		"-i", target,
		"-frames:v", "1",
		"-vf", "scale=240:-2",
		"-q:v", "5",
		tmpPath,
	)
	hideCommandWindow(cmd)
	if runErr := cmd.Run(); runErr != nil {
		_ = os.Remove(tmpPath)
		http.NotFound(w, r)
		return
	}
	if renameErr := os.Rename(tmpPath, outPath); renameErr != nil {
		_ = os.Remove(tmpPath)
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	serveLocalFile(w, r, outPath)
}

// RemoteImageURL 将远端图片地址包装为带磁盘缓存的本地代理 URL。
func (s *Server) RemoteImageURL(sourceID, rawURL string) string {
	if rawURL == "" {
		return ""
	}
	encoded := base64.RawURLEncoding.EncodeToString([]byte(rawURL))
	return fmt.Sprintf("%s/stream/remote-image?src=%s&u=%s", s.baseURL, url.QueryEscape(sourceID), url.QueryEscape(encoded))
}

// isTMDBImage 只允许读取专用缓存目录下的普通图片，拒绝链接和子目录。
func (s *Server) isTMDBImage(path string) bool {
	dir := filepath.Join(s.cacheDir, "tmdb")
	if s.cacheDir == "" || filepath.Dir(path) != dir {
		return false
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".avif":
	default:
		return false
	}
	parent, err := os.Lstat(dir)
	if err != nil || !parent.IsDir() {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// visitImages 仅遍历图片和 TMDB 缓存，避免影响弹幕等其他子目录。
func (s *Server) visitImages(visit func(string, os.FileInfo) error) error {
	var errs []error
	for _, dir := range []string{s.cacheDir, filepath.Join(s.cacheDir, "tmdb")} {
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			if dir != s.cacheDir && !s.isTMDBImage(path) {
				continue
			}
			fi, err := e.Info()
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			if err := visit(path, fi); err != nil && !os.IsNotExist(err) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// CacheStats 统计本机所有图片缓存。
func (s *Server) CacheStats() (int, int64) {
	var count int
	var total int64
	_ = s.visitImages(func(_ string, fi os.FileInfo) error { count++; total += fi.Size(); return nil })
	return count, total
}

// ClearCache 按照与统计相同的范围清理图片。
func (s *Server) ClearCache() error {
	return s.visitImages(func(path string, _ os.FileInfo) error { return os.Remove(path) })
}

func (s *Server) handleRemoteImage(w http.ResponseWriter, r *http.Request) {
	srcID := r.URL.Query().Get("src")
	encoded := r.URL.Query().Get("u")
	if encoded == "" {
		http.NotFound(w, r)
		return
	}
	rawBytes, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		http.Error(w, "invalid url", http.StatusBadRequest)
		return
	}
	targetURL := string(rawBytes)
	sum := sha256.Sum256([]byte(targetURL))
	cachePath := filepath.Join(s.cacheDir, hex.EncodeToString(sum[:])+".img")

	// 命中本地磁盘缓存直接返回
	if info, err := os.Stat(cachePath); err == nil && !info.IsDir() && info.Size() > 0 {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		serveLocalFile(w, r, cachePath)
		return
	}

	var src model.MediaSource
	if srcID != "" {
		if loaded, err := s.store.GetSource(srcID); err == nil && loaded != nil {
			src = *loaded
		}
	}
	httpClient := emby.BuildHTTPClient(src)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, targetURL, nil)
	if err != nil {
		http.Error(w, "bad url", http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", model.UserAgent())
	if src.Type == model.SourceAniRSS {
		if key := strings.TrimSpace(src.APIKey); key != "" {
			req.Header.Set("x-api-key", key)
		}
	}
	resp, err := httpClient.Do(req)
	if err != nil || resp.StatusCode >= 400 {
		if resp != nil {
			_ = resp.Body.Close()
		}
		http.Error(w, "fetch remote image failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 15<<20))
	if err != nil || len(data) == 0 {
		http.Error(w, "empty image", http.StatusBadGateway)
		return
	}
	tmp := cachePath + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, cachePath)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}

func (s *Server) handleVideo(w http.ResponseWriter, r *http.Request) {
	epID := strings.TrimPrefix(r.URL.Path, "/stream/video/")
	epID, _ = url.PathUnescape(epID)
	if epID == "" {
		http.NotFound(w, r)
		return
	}
	ep, err := s.store.GetLocalEpisode(epID)
	if err != nil || ep == nil || ep.FilePath == "" {
		http.NotFound(w, r)
		return
	}
	serveLocalFile(w, r, ep.FilePath)
}

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	encoded := r.URL.Query().Get("p")
	if encoded == "" {
		http.NotFound(w, r)
		return
	}
	rawPath, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	target := filepath.Clean(string(rawPath))
	if !s.isAllowedPath(target) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	serveLocalFile(w, r, target)
}

// isAllowedPath 校验请求路径是否位于已配置的本地播放源目录内，防止任意文件读取。
func (s *Server) isAllowedPath(target string) bool {
	if s.isTMDBImage(target) {
		return true
	}
	if s.store == nil {
		return false
	}
	sources, err := s.store.ListSources()
	if err != nil {
		return false
	}
	cleanTarget := filepath.Clean(target)
	for _, src := range sources {
		if src.Type != model.SourceLocal {
			continue
		}
		for _, root := range src.LocalPaths {
			cleanRoot := filepath.Clean(root)
			if cleanTarget == cleanRoot || strings.HasPrefix(cleanTarget, cleanRoot+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

func serveLocalFile(w http.ResponseWriter, r *http.Request, filePath string) {
	f, err := os.Open(filePath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Range, Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
