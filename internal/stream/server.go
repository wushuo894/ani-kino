package stream

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wushuo894/ani-kino/internal/bluray"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/source/emby"
	"github.com/wushuo894/ani-kino/internal/store"
	"golang.org/x/sync/singleflight"
)

const (
	defaultTMDBImageBase = "https://image.tmdb.org/t/p"
	defaultMaxCacheMB    = 2048
	preferredListenAddr  = "127.0.0.1:47621" // 优先固定高位回环端口，使 WebView HTTP 磁盘缓存跨重启持续命中
	cacheEvictLowRatio   = 0.85              // 超限时一次清理至上限的 85%，避免边界频繁扫描
	cachePruneWriteStep  = 16 << 20          // 每累计写入 16 MB 触发一次后台上限检查
	cachePruneMinElapsed = 5 * time.Minute   // 或距上次检查满 5 分钟且有新写入时触发
	cacheTouchInterval   = 1 * time.Hour     // 命中缓存时按 1 小时节流刷新 ModTime 维持近似 LRU
)

// Server 提供本地回环 HTTP Range 视频流、本地文件与远端图片磁盘缓存代理服务。
type Server struct {
	store         *store.Store
	cacheDir      string
	tmdbImageBase string
	ln            net.Listener
	httpSrv       *http.Server
	baseURL       string

	proxyMu          sync.RWMutex
	proxySessions    map[string]*rangeProxySession
	subtitleProxyKey string
	playbackHLSDirs  sync.Map // 会话标识到 FFmpeg 输出目录。
	playbackSpeed    playbackSpeedMeter

	allowedMu     sync.RWMutex
	allowedRoots  []string
	allowedVer    uint64
	allowedLoaded bool

	ffmpegMu       sync.RWMutex
	ffmpegResolver func() string
	thumbSem       chan struct{}
	thumbColor     sync.Map // 按源和提示缓存已探明的视频色彩模式。

	remoteMu       sync.RWMutex
	remoteVer      uint64
	remoteClients  map[string]*cachedRemoteClient
	remoteFailover func(context.Context, model.MediaSource, string, error) bool

	isoMu      sync.Mutex
	isoStreams map[string]*bluray.Stream

	imgFlights singleflight.Group
	artworkSem chan struct{}

	imgHeaderMu       sync.RWMutex
	imgHeaderProvider func(src model.MediaSource, targetURL string) map[string]string

	maxCacheBytes  atomic.Int64 // 0 表示不限制
	writtenSince   atomic.Int64
	lastPruneUnix  atomic.Int64
	pruningRunning atomic.Bool
	lastImgErrUnix atomic.Int64
}

type remoteImageResult struct {
	data        []byte
	contentType string
	status      int
}

type cachedRemoteClient struct {
	source           model.MediaSource
	scheme           string
	webdav           *mediafs.WebDAVFS
	openlist         *mediafs.OpenListFS
	smb              *mediafs.SMBFS
	nfs              *mediafs.NFSFS
	lastVideoErrUnix atomic.Int64
}

// Start 启动本地回环流媒体与图片缓存 HTTP 服务（优先复用固定回环端口，被占用时回退随机端口）。
func Start(st *store.Store, cacheDir string) (*Server, error) {
	ln, err := net.Listen("tcp", preferredListenAddr)
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
	}
	_ = os.MkdirAll(cacheDir, 0o700)
	s := &Server{
		store:            st,
		cacheDir:         cacheDir,
		tmdbImageBase:    defaultTMDBImageBase,
		ln:               ln,
		baseURL:          "http://" + ln.Addr().String(),
		thumbSem:         make(chan struct{}, 2),
		artworkSem:       make(chan struct{}, 3),
		subtitleProxyKey: rand.Text(),
	}
	s.SetMaxCacheMB(defaultMaxCacheMB)

	mux := http.NewServeMux()
	mux.HandleFunc("/stream/video/", s.handleVideo)
	mux.HandleFunc("/stream/file", s.handleFile)
	mux.HandleFunc("/stream/remote-image", s.handleRemoteImage)
	mux.HandleFunc("/stream/seek-thumb", s.handleSeekThumb)
	mux.HandleFunc("/stream/proxy-range", s.handleProxyRange)
	mux.HandleFunc("/stream/proxy-range/", s.handleProxyRange)
	mux.HandleFunc(dashProxyPath, s.handleDASHProxy)
	mux.HandleFunc("/stream/proxy-subtitle/", s.handleProxySubtitle)
	mux.HandleFunc("/stream/bluray-iso", s.handleBlurayISO)
	mux.HandleFunc(playbackHLSPrefix, s.handlePlaybackHLS)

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

// SetFFmpegResolver 注入动态 ffmpeg 查找回调（优先使用应用内置下载的 ffmpeg，下载完成无需重启即可生效）。
func (s *Server) SetFFmpegResolver(fn func() string) {
	s.ffmpegMu.Lock()
	s.ffmpegResolver = fn
	s.ffmpegMu.Unlock()
}

func (s *Server) resolveFFmpegPath() string {
	s.ffmpegMu.RLock()
	fn := s.ffmpegResolver
	s.ffmpegMu.RUnlock()
	if fn != nil {
		if bin := strings.TrimSpace(fn()); bin != "" {
			return bin
		}
	}
	if bin, err := exec.LookPath("ffmpeg"); err == nil {
		return bin
	}
	return ""
}

// SetImageHeaderProvider 注册远端图片回源的自定义请求头回调（供插件源附带鉴权头）。
func (s *Server) SetImageHeaderProvider(fn func(src model.MediaSource, targetURL string) map[string]string) {
	s.imgHeaderMu.Lock()
	s.imgHeaderProvider = fn
	s.imgHeaderMu.Unlock()
}

// Close 关闭 HTTP 流服务并释放所有已缓存的远程文件系统长连接会话。
func (s *Server) Close() error {
	s.clearBlurayISOSessions()
	s.clearRemoteClients()
	if s.httpSrv != nil {
		return s.httpSrv.Close()
	}
	return nil
}

// FileURL 将本地文件路径编码为可访问的本地 HTTP URL（附带文件修改时间避免强制覆盖图片后 WebView 缓存旧图）。
func (s *Server) FileURL(localPath string) string {
	if localPath == "" {
		return ""
	}
	encoded := base64.RawURLEncoding.EncodeToString([]byte(localPath))
	if mediafs.IsRemotePath(localPath) {
		// 远程 URI 的版本由图片缓存管理，避免把它交给操作系统查询文件状态。
		return fmt.Sprintf("%s/stream/file?p=%s", s.baseURL, url.QueryEscape(encoded))
	}
	if info, err := os.Stat(localPath); err == nil && !info.IsDir() {
		return fmt.Sprintf("%s/stream/file?p=%s&v=%d", s.baseURL, url.QueryEscape(encoded), info.ModTime().Unix())
	}
	return fmt.Sprintf("%s/stream/file?p=%s", s.baseURL, url.QueryEscape(encoded))
}

// VideoURL 返回按单集 ID 访问的 HTTP Range 视频流 URL。
func (s *Server) VideoURL(episodeID string) string {
	if episodeID == "" {
		return ""
	}
	return fmt.Sprintf("%s/stream/video/%s", s.baseURL, url.PathEscape(episodeID))
}

// seekThumbCacheVersion 使界面和磁盘同时避开旧版色彩映射结果。
const seekThumbCacheVersion = "6"
const seekThumbBucketSeconds = 5

// SeekThumbURL 返回指定时间的缩略图 URL。版本号使 WebView 忽略旧版未做 HDR 映射的缓存。
func (s *Server) SeekThumbURL(target string, sec int, hdrMode ...string) string {
	if strings.TrimSpace(target) == "" || sec < 0 {
		return ""
	}
	query := url.Values{
		"t": {strconv.Itoa(sec / seekThumbBucketSeconds * seekThumbBucketSeconds)},
		"p": {base64.RawURLEncoding.EncodeToString([]byte(target))},
		"v": {seekThumbCacheVersion},
	}
	if len(hdrMode) > 0 {
		if mode := normalizeSeekThumbHDR(hdrMode[0]); mode != "" {
			query.Set("hdr", mode)
		}
	}
	return s.baseURL + "/stream/seek-thumb?" + query.Encode()
}

func (s *Server) handleSeekThumb(w http.ResponseWriter, r *http.Request) {
	secStr := r.URL.Query().Get("t")
	encoded := r.URL.Query().Get("p")
	hdrMode := normalizeSeekThumbHDR(r.URL.Query().Get("hdr"))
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
	ffmpegBin := s.resolveFFmpegPath()
	if ffmpegBin == "" {
		http.NotFound(w, r)
		return
	}

	thumbDir := filepath.Join(s.cacheDir, "seek-thumbs")
	_ = os.MkdirAll(thumbDir, 0o700)
	sum := sha256.Sum256([]byte(fmt.Sprintf("sdr-v%s:%s@%d:%s", seekThumbCacheVersion, target, sec, hdrMode)))
	outPath := filepath.Join(thumbDir, hex.EncodeToString(sum[:12])+".jpg")

	if info, statErr := os.Stat(outPath); statErr == nil && info.Size() > 0 {
		touchCacheFile(outPath, info.ModTime())
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		serveLocalFile(w, r, outPath)
		return
	}

	// 限制同时运行的 ffmpeg 抽帧进程数（最多 2 个），且客户端取消请求时立即放弃排队
	select {
	case s.thumbSem <- struct{}{}:
		defer func() { <-s.thumbSem }()
	case <-r.Context().Done():
		return
	}

	// 二次检查缓存：等待并发槽位期间可能已有同时间戳缩略图生成完毕
	if info, statErr := os.Stat(outPath); statErr == nil && info.Size() > 0 {
		touchCacheFile(outPath, info.ModTime())
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		serveLocalFile(w, r, outPath)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	tmpPath := fmt.Sprintf("%s.%d.tmp.jpg", outPath, time.Now().UnixNano())
	defer os.Remove(tmpPath)

	if err := s.writeSeekThumb(ctx, ffmpegBin, target, sec, hdrMode, tmpPath); err != nil {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}
	if renameErr := os.Rename(tmpPath, outPath); renameErr != nil {
		_ = os.Remove(tmpPath)
		http.NotFound(w, r)
		return
	}
	if info, statErr := os.Stat(outPath); statErr == nil && info.Size() > 0 {
		s.recordCacheWrite(info.Size())
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	serveLocalFile(w, r, outPath)
}

// writeSeekThumb 先取时间桶起点。只有取到接近纯黑的画面才尝试同一时间桶内的其他帧。
func (s *Server) writeSeekThumb(ctx context.Context, ffmpegBin, target string, sec int, hdrMode, tmpPath string) error {
	return selectSeekThumb(func(offset int) (bool, error) {
		_ = os.Remove(tmpPath)
		frame, probeTarget := s.seekThumbFrameAt(ctx, target, sec+offset)
		colorKey := sha256.Sum256([]byte(probeTarget + "\x00" + hdrMode))
		mode := hdrMode
		if cached, ok := s.thumbColor.Load(colorKey); ok {
			mode = cached.(string)
		} else {
			probeCtx, stop := context.WithTimeout(ctx, 3*time.Second)
			if detected, ok := probeSeekThumbColor(probeCtx, ffmpegBin, probeTarget, hdrMode); ok {
				mode = detected
				s.thumbColor.Store(colorKey, detected)
			}
			stop()
		}
		if err := extractSeekThumb(ctx, ffmpegBin, frame, mode, tmpPath); err != nil {
			return false, err
		}
		return seekThumbHasPicture(tmpPath)
	})
}

// RemoteImageURL 将远端图片地址包装为带磁盘缓存的本地代理 URL。
func (s *Server) RemoteImageURL(sourceID, rawURL string) string {
	if rawURL == "" {
		return ""
	}
	encoded := base64.RawURLEncoding.EncodeToString([]byte(rawURL))
	return fmt.Sprintf("%s/stream/remote-image?src=%s&u=%s", s.baseURL, url.QueryEscape(sourceID), url.QueryEscape(encoded))
}

// isTMDBImagePath 校验路径是否位于专用 TMDB 缓存目录下且为合法图片扩展名（允许文件暂不存在以支持自动回源）。
func (s *Server) isTMDBImagePath(path string) bool {
	dir := filepath.Join(s.cacheDir, "tmdb")
	if s.cacheDir == "" || filepath.Dir(path) != dir {
		return false
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".avif":
	default:
		return false
	}
	if parent, err := os.Lstat(dir); err == nil {
		if !parent.IsDir() || parent.Mode()&os.ModeSymlink != 0 {
			return false
		}
	} else if !os.IsNotExist(err) {
		return false
	}
	if info, err := os.Lstat(path); err == nil {
		return info.Mode().IsRegular()
	} else if !os.IsNotExist(err) {
		return false
	}
	return true
}

// isTMDBImage 只允许匹配已存在于专用缓存目录下的普通图片，拒绝链接和子目录。
func (s *Server) isTMDBImage(path string) bool {
	if !s.isTMDBImagePath(path) {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// parseTMDBRestoreURL 从可逆文件名（如 w500_abc123.jpg）还原 TMDB 原图下载地址。
func (s *Server) parseTMDBRestoreURL(path string) (string, bool) {
	if !s.isTMDBImagePath(path) {
		return "", false
	}
	base := filepath.Base(path)
	idx := strings.IndexByte(base, '_')
	if idx <= 0 || idx >= len(base)-1 {
		return "", false
	}
	size := base[:idx]
	fileName := base[idx+1:]
	switch size {
	case "w92", "w154", "w185", "w300", "w342", "w500", "w780", "w1280", "original":
	default:
		return "", false
	}
	if strings.Contains(fileName, "..") || strings.ContainsAny(fileName, `/\`) {
		return "", false
	}
	for _, r := range fileName {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_') {
			return "", false
		}
	}
	imgBase := strings.TrimRight(s.tmdbImageBase, "/")
	if imgBase == "" {
		imgBase = defaultTMDBImageBase
	}
	return imgBase + "/" + size + "/" + fileName, true
}

// restoreTMDBImage 在本地 TMDB 缓存图片被清理后自动回源重新下载并写回缓存目录。
func (s *Server) restoreTMDBImage(ctx context.Context, dstPath, rawURL string) ([]byte, string, error) {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return nil, "", err
	}
	client := netproxy.SharedHTTPClient(false, 20*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("tmdb image status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 15<<20))
	if err != nil || len(data) == 0 {
		return nil, "", errors.New("empty tmdb image")
	}
	tmp := dstPath + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		if os.Rename(tmp, dstPath) == nil {
			s.recordCacheWrite(int64(len(data)))
		} else {
			_ = os.Remove(tmp)
		}
	}
	return data, resp.Header.Get("Content-Type"), nil
}

// visitImages 遍历所有可再生本地缓存文件（远端图片、TMDB 图、进度条缩略图与繁转简字幕）。
func (s *Server) visitImages(visit func(string, os.FileInfo) error) error {
	var errs []error
	tmdbDir := filepath.Join(s.cacheDir, "tmdb")
	dirs := []string{
		s.cacheDir,
		tmdbDir,
		filepath.Join(s.cacheDir, "seek-thumbs"),
		filepath.Join(s.cacheDir, "subtitles"),
	}
	for _, dir := range dirs {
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
			if dir == tmdbDir && !s.isTMDBImage(path) {
				continue
			}
			fi, err := os.Lstat(path)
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

// SetMaxCacheMB 更新缓存磁盘占用上限（MB，<=0 表示不限制）。
func (s *Server) SetMaxCacheMB(mb int) {
	if mb <= 0 {
		s.maxCacheBytes.Store(0)
		return
	}
	s.maxCacheBytes.Store(int64(mb) << 20)
}

// EnforceCacheLimitAsync 在后台单飞执行缓存上限检查与 LRU 淘汰，不阻塞调用方。
func (s *Server) EnforceCacheLimitAsync() {
	if s.maxCacheBytes.Load() <= 0 {
		return
	}
	if !s.pruningRunning.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.pruningRunning.Store(false)
		removed, freed := s.EnforceCacheLimit()
		if removed > 0 {
			log.Printf("[AniKino][Cache] 自动清理 %d 个过期缓存文件，释放 %.1f MB", removed, float64(freed)/(1024*1024))
		}
	}()
}

// EnforceCacheLimit 同步检查缓存总大小；若超出上限，按最久未访问顺序清理至 85% 水位。
func (s *Server) EnforceCacheLimit() (removed int, freedBytes int64) {
	maxBytes := s.maxCacheBytes.Load()
	s.lastPruneUnix.Store(time.Now().Unix())
	s.writtenSince.Store(0)
	if maxBytes <= 0 || s.cacheDir == "" {
		return 0, 0
	}

	type cacheEntry struct {
		path    string
		size    int64
		modTime time.Time
	}
	var entries []cacheEntry
	var total int64
	_ = s.visitImages(func(path string, fi os.FileInfo) error {
		sz := fi.Size()
		total += sz
		entries = append(entries, cacheEntry{
			path:    path,
			size:    sz,
			modTime: fi.ModTime(),
		})
		return nil
	})
	if total <= maxBytes {
		return 0, 0
	}

	targetBytes := int64(float64(maxBytes) * cacheEvictLowRatio)
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].modTime.Before(entries[j].modTime)
	})
	for _, item := range entries {
		if total <= targetBytes {
			break
		}
		if err := os.Remove(item.path); err == nil {
			total -= item.size
			removed++
			freedBytes += item.size
		}
	}
	return removed, freedBytes
}

func (s *Server) recordCacheWrite(written int64) {
	if written <= 0 || s.maxCacheBytes.Load() <= 0 {
		return
	}
	acc := s.writtenSince.Add(written)
	last := s.lastPruneUnix.Load()
	if acc >= cachePruneWriteStep || time.Since(time.Unix(last, 0)) >= cachePruneMinElapsed {
		s.EnforceCacheLimitAsync()
	}
}

func touchCacheFile(path string, modTime time.Time) {
	if time.Since(modTime) < cacheTouchInterval {
		return
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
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
	// 远端内容仅作为图片使用，直接打开回环地址时也不执行其中的脚本。
	w.Header().Set("Content-Security-Policy", "sandbox")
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

	if edge := artworkPreviewEdge(r); edge > 0 {
		s.serveArtworkPreview(w, r, cachePath, edge, func(ctx context.Context) ([]byte, string, error) {
			data, ct, _, err := s.fetchRemoteImageSingleflight(ctx, cachePath, srcID, targetURL)
			return data, ct, err
		})
		return
	}
	if serveCachedRemoteFile(w, r, cachePath, "") {
		return
	}

	data, ct, status, fetchErr := s.fetchRemoteImageSingleflight(r.Context(), cachePath, srcID, targetURL)
	if fetchErr != nil || len(data) == 0 {
		if status >= 400 {
			http.Error(w, "fetch remote image failed", http.StatusBadGateway)
		} else {
			http.Error(w, "empty image", http.StatusBadGateway)
		}
		return
	}
	if ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}

// fetchRemoteImageSingleflight 对同一远端图片的并发回源请求做合并去重，避免首页多处引用同一张图时重复向远端下载与写盘。
func (s *Server) fetchRemoteImageSingleflight(ctx context.Context, cachePath, srcID, targetURL string) ([]byte, string, int, error) {
	result := s.imgFlights.DoChan(cachePath, func() (any, error) {
		// 预览和原图共用冷缓存请求，首次缩图可直接读取旧的磁盘缓存。
		if data, err := os.ReadFile(cachePath); err == nil && len(data) > 0 {
			return remoteImageResult{data, artworkContentType(data), http.StatusOK}, nil
		}
		data, contentType, status, err := s.fetchRemoteImage(cachePath, srcID, targetURL)
		return remoteImageResult{data, contentType, status}, err
	})
	select {
	case shared := <-result:
		image := shared.Val.(remoteImageResult)
		return image.data, image.contentType, image.status, shared.Err
	case <-ctx.Done():
		return nil, "", http.StatusGatewayTimeout, ctx.Err()
	}
}

// fetchRemoteImage 下载并缓存图片，单个等待者取消时继续为其他等待者回源。
func (s *Server) fetchRemoteImage(cachePath, srcID, targetURL string) ([]byte, string, int, error) {
	// 使用独立超时上下文执行上游拉取，避免首个请求被客户端取消后连带中断其他等待中的同图请求
	fetchCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	var src model.MediaSource
	if srcID != "" && s.store != nil {
		if loaded, err := s.store.GetSource(srcID); err == nil && loaded != nil {
			src = *loaded
		}
	}
	httpClient := emby.BuildHTTPClient(src)
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, "", http.StatusBadRequest, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	if src.Type == model.SourceAniRSS {
		if key := strings.TrimSpace(src.APIKey); key != "" {
			req.Header.Set("x-api-key", key)
		}
	}
	s.imgHeaderMu.RLock()
	hdrFn := s.imgHeaderProvider
	s.imgHeaderMu.RUnlock()
	if hdrFn != nil && src.ID != "" {
		for k, v := range hdrFn(src, targetURL) {
			key := strings.TrimSpace(k)
			if key == "" || v == "" || strings.EqualFold(key, "User-Agent") {
				continue
			}
			req.Header.Set(key, v)
		}
	}
	resp, err := httpClient.Do(req)
	if err != nil || resp.StatusCode >= 400 {
		status := http.StatusBadGateway
		if resp != nil {
			status = resp.StatusCode
			_ = resp.Body.Close()
		}
		s.logRemoteImageError(srcID, status, err)
		if err == nil {
			err = fmt.Errorf("HTTP %d", status)
		}
		return nil, "", status, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 15<<20))
	if err != nil || len(data) == 0 {
		s.logRemoteImageError(srcID, resp.StatusCode, err)
		if err == nil {
			err = errors.New("empty image")
		}
		return nil, "", resp.StatusCode, err
	}

	s.writeRemoteFileCache(cachePath, data)
	contentType := resp.Header.Get("Content-Type")
	// 部分代码托管站点的 SVG 图标会以 text/plain 返回。
	if isSVGImage(data) {
		contentType = "image/svg+xml"
	}
	return data, contentType, http.StatusOK, nil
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
	if strings.EqualFold(filepath.Ext(ep.FilePath), ".iso") {
		s.serveBlurayISO(w, r, ep.FilePath)
		return
	}
	if mediafs.IsRemotePath(ep.FilePath) {
		s.serveRemoteVideo(w, r, ep.FilePath)
		return
	}
	serveLocalFile(w, r, ep.FilePath)
}

func (s *Server) clearRemoteClients() {
	s.remoteMu.Lock()
	old := s.remoteClients
	s.remoteClients = nil
	s.remoteMu.Unlock()
	for _, c := range old {
		if c.smb != nil {
			_ = c.smb.Close()
		}
		if c.nfs != nil {
			_ = c.nfs.Close()
		}
	}
}

// getRemoteClient 按 (sourceID, Store.SourceVersion) 复用远程文件系统客户端与底层连接/直链缓存；
// 当播放源配置更新或删除时自动销毁旧连接并重建。
func (s *Server) getRemoteClient(scheme, sourceID string) (*cachedRemoteClient, error) {
	if s.store == nil {
		return nil, errors.New("store unavailable")
	}
	ver := s.store.SourceVersion()
	s.remoteMu.RLock()
	if s.remoteVer == ver && s.remoteClients != nil {
		if c, ok := s.remoteClients[sourceID]; ok && c.scheme == scheme {
			s.remoteMu.RUnlock()
			return c, nil
		}
	}
	s.remoteMu.RUnlock()

	src, err := s.store.GetSource(sourceID)
	if err != nil || src == nil || src.Type != scheme {
		return nil, errors.New("source not found")
	}
	entry := &cachedRemoteClient{source: *src, scheme: scheme}
	switch scheme {
	case model.SourceWebDAV:
		dav, cErr := mediafs.NewWebDAV(*src)
		if cErr != nil {
			return nil, cErr
		}
		entry.webdav = dav
	case model.SourceOpenList:
		ol, cErr := mediafs.NewOpenListFS(*src)
		if cErr != nil {
			return nil, cErr
		}
		entry.openlist = ol
	case model.SourceSMB:
		smbFS, cErr := mediafs.NewSMB(*src)
		if cErr != nil {
			return nil, cErr
		}
		entry.smb = smbFS
	case model.SourceNFS:
		nfsFS, cErr := mediafs.NewNFS(*src)
		if cErr != nil {
			return nil, cErr
		}
		entry.nfs = nfsFS
	default:
		return nil, errors.New("unsupported scheme")
	}

	var stale map[string]*cachedRemoteClient
	s.remoteMu.Lock()
	if s.remoteVer != ver {
		stale = s.remoteClients
		s.remoteClients = make(map[string]*cachedRemoteClient)
		s.remoteVer = ver
	} else if s.remoteClients == nil {
		s.remoteClients = make(map[string]*cachedRemoteClient)
	}
	if existing, ok := s.remoteClients[sourceID]; ok && existing.scheme == scheme {
		s.remoteMu.Unlock()
		if entry.smb != nil {
			_ = entry.smb.Close()
		}
		if entry.nfs != nil {
			_ = entry.nfs.Close()
		}
		return existing, nil
	}
	s.remoteClients[sourceID] = entry
	s.remoteMu.Unlock()

	for _, c := range stale {
		if c.smb != nil {
			_ = c.smb.Close()
		}
		if c.nfs != nil {
			_ = c.nfs.Close()
		}
	}
	return entry, nil
}

// SetRemoteFailover 注册远程视频请求的线路回退处理器。
func (s *Server) SetRemoteFailover(fn func(context.Context, model.MediaSource, string, error) bool) {
	s.remoteMu.Lock()
	s.remoteFailover = fn
	s.remoteMu.Unlock()
}

// openHTTPRemoteVideo 在写出响应头之前尝试切线，并保留原始 Range。
func (s *Server) openHTTPRemoteVideo(ctx context.Context, cli *cachedRemoteClient, remotePath, byteRange string, allowFailover bool) (*http.Response, error) {
	open := func(c *cachedRemoteClient) (*http.Response, error) {
		if c.webdav != nil {
			return c.webdav.DoRangeRequest(ctx, remotePath, byteRange)
		}
		return c.openlist.OpenStream(ctx, remotePath, byteRange)
	}
	resp, err := open(cli)
	cause := err
	if resp != nil && cause == nil {
		cause = netproxy.HTTPStatusError{Code: resp.StatusCode, Message: resp.Status}
	}
	if !allowFailover || !netproxy.IsConnectionFailure(cause) {
		return resp, err
	}
	s.remoteMu.RLock()
	failover := s.remoteFailover
	s.remoteMu.RUnlock()
	if failover == nil || !failover(ctx, cli.source, remotePath, cause) {
		return resp, err
	}
	if resp != nil {
		_ = resp.Body.Close()
	}
	next, err := s.getRemoteClient(cli.scheme, cli.source.ID)
	if err != nil {
		return nil, err
	}
	retryResp, retryErr := open(next)
	retryStatus := 0
	if retryResp != nil {
		retryStatus = retryResp.StatusCode
	}
	// 只有实际换线后才记录备用线路的回源结果。
	log.Printf("[AniKino][Stream] origin_failover source=%q type=%q status=%d error=%s",
		cli.source.ID, cli.scheme, retryStatus, netproxy.DiagnosticError(retryErr))
	return retryResp, retryErr
}

// logVideoOriginError 按远程客户端限频，跳过切集或拖动进度造成的请求取消。
func (c *cachedRemoteClient) logVideoOriginError(ctx context.Context, status int, err error) {
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return
	}
	now := time.Now().Unix()
	prev := c.lastVideoErrUnix.Load()
	if now-prev < 5 || !c.lastVideoErrUnix.CompareAndSwap(prev, now) {
		return
	}
	log.Printf("[AniKino][Stream] origin_failed source=%q type=%q status=%d error=%s",
		c.source.ID, c.scheme, status, netproxy.DiagnosticError(err))
}

// serveRemoteVideo 转发远端媒体并限频记录回源失败。
func (s *Server) serveRemoteVideo(w http.ResponseWriter, r *http.Request, remotePath string) {
	scheme, sourceID, _, ok := mediafs.ParseRemotePath(remotePath)
	if !ok || s.store == nil {
		http.NotFound(w, r)
		return
	}
	cli, err := s.getRemoteClient(scheme, sourceID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch scheme {
	case model.SourceWebDAV, model.SourceOpenList:
		ctx := r.Context()
		isPlayback := r.UserAgent() != model.DownloadUserAgent()
		if isPlayback {
			ctx = netproxy.PlaybackContext(ctx)
		}
		resp, err := s.openHTTPRemoteVideo(ctx, cli, remotePath, r.Header.Get("Range"), isPlayback)
		if err != nil {
			cli.logVideoOriginError(r.Context(), 0, err)
			http.Error(w, "fetch remote stream failed", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			cli.logVideoOriginError(r.Context(), resp.StatusCode, nil)
		}

		for _, hdr := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
			if val := resp.Header.Get(hdr); val != "" {
				w.Header().Set(hdr, val)
			}
		}
		if w.Header().Get("Accept-Ranges") == "" {
			w.Header().Set("Accept-Ranges", "bytes")
		}
		w.WriteHeader(resp.StatusCode)
		if r.Method != http.MethodHead {
			var src io.Reader = resp.Body
			if isPlayback {
				src = countingReader{r: resp.Body, onAdd: s.recordPlaybackBytes}
			}
			if _, err := io.Copy(w, src); err != nil {
				cli.logVideoOriginError(r.Context(), resp.StatusCode, err)
			}
		}
	case model.SourceSMB:
		rc, name, modTime, err := cli.smb.OpenSeekable(r.Context(), remotePath)
		if err != nil {
			if errors.Is(err, mediafs.ErrNotExist) {
				http.NotFound(w, r)
				return
			}
			cli.logVideoOriginError(r.Context(), 0, err)
			http.Error(w, "open smb stream failed", http.StatusBadGateway)
			return
		}
		defer rc.Close()
		out := w
		if r.UserAgent() != model.DownloadUserAgent() {
			out = &countingResponseWriter{ResponseWriter: w, onAdd: s.recordPlaybackBytes}
		}
		http.ServeContent(out, r, name, modTime, rc)
	case model.SourceNFS:
		rc, name, modTime, err := cli.nfs.OpenSeekable(r.Context(), remotePath)
		if err != nil {
			if errors.Is(err, mediafs.ErrNotExist) {
				http.NotFound(w, r)
				return
			}
			cli.logVideoOriginError(r.Context(), 0, err)
			http.Error(w, "open nfs stream failed", http.StatusBadGateway)
			return
		}
		defer rc.Close()
		out := w
		if r.UserAgent() != model.DownloadUserAgent() {
			out = &countingResponseWriter{ResponseWriter: w, onAdd: s.recordPlaybackBytes}
		}
		http.ServeContent(out, r, name, modTime, rc)
	default:
		http.NotFound(w, r)
	}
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
	rawStr := string(rawPath)
	if mediafs.IsRemotePath(rawStr) {
		// 只有播放器挂载的外挂字幕使用播放回源策略，其他远程文件仍走全局代理。
		if r.URL.Query().Get("playback") == "1" {
			r = r.WithContext(netproxy.PlaybackContext(r.Context()))
		}
		s.serveRemoteFile(w, r, rawStr)
		return
	}
	target := filepath.Clean(rawStr)
	if !s.isAllowedPath(target) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if edge := artworkPreviewEdge(r); edge > 0 && s.tryLocalArtworkPreview(w, r, target, edge) {
		return
	}
	if s.isTMDBImagePath(target) {
		if info, err := os.Stat(target); err == nil && !info.IsDir() && info.Size() > 0 {
			touchCacheFile(target, info.ModTime())
			w.Header().Set("Cache-Control", "public, max-age=86400")
			serveLocalFile(w, r, target)
			return
		}
		if rawURL, ok := s.parseTMDBRestoreURL(target); ok {
			if data, ct, err := s.restoreTMDBImage(r.Context(), target, rawURL); err == nil {
				if ct != "" {
					w.Header().Set("Content-Type", ct)
				}
				w.Header().Set("Cache-Control", "public, max-age=86400")
				_, _ = w.Write(data)
				return
			}
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	serveLocalFile(w, r, target)
}

// serveRemoteFile 代理已配置远端文件系统上的图片、外挂字幕与弹幕。
func (s *Server) serveRemoteFile(w http.ResponseWriter, r *http.Request, remotePath string) {
	scheme, sourceID, relPath, ok := mediafs.ParseRemotePath(remotePath)
	if !ok || s.store == nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	cli, err := s.getRemoteClient(scheme, sourceID)
	if err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	contentType := mime.TypeByExtension(strings.ToLower(path.Ext(relPath)))
	sum := sha256.Sum256([]byte("remotefs:" + remotePath))
	cachePath := filepath.Join(s.cacheDir, hex.EncodeToString(sum[:])+".img")
	isArtwork := strings.HasPrefix(contentType, "image/")
	if edge := artworkPreviewEdge(r); isArtwork && edge > 0 {
		s.serveArtworkPreview(w, r, cachePath, edge, func(ctx context.Context) ([]byte, string, error) {
			data, err := s.loadRemoteArtwork(ctx, cli, cachePath, remotePath)
			return data, contentType, err
		})
		return
	}
	if serveCachedRemoteFile(w, r, cachePath, contentType) {
		return
	}
	if isArtwork {
		data, err := s.loadRemoteArtwork(r.Context(), cli, cachePath, remotePath)
		writeRemoteFileResponse(w, data, contentType, err)
		return
	}
	data, err := cli.readRemoteFile(r.Context(), remotePath)
	if err == nil {
		s.writeRemoteFileCache(cachePath, data)
	}
	writeRemoteFileResponse(w, data, contentType, err)
}

// loadRemoteArtwork 合并远程文件系统上同一张原图的回源请求，并保留已有磁盘缓存。
func (s *Server) loadRemoteArtwork(ctx context.Context, cli *cachedRemoteClient, cachePath, remotePath string) ([]byte, error) {
	result := s.imgFlights.DoChan(cachePath, func() (any, error) {
		if data, err := os.ReadFile(cachePath); err == nil && len(data) > 0 {
			return data, nil
		}
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
		defer cancel()
		data, err := cli.readRemoteFile(fetchCtx, remotePath)
		if err == nil {
			s.writeRemoteFileCache(cachePath, data)
		} else {
			s.logRemoteImageError(cli.source.ID, http.StatusBadGateway, err)
		}
		return data, err
	})
	select {
	case shared := <-result:
		return shared.Val.([]byte), shared.Err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// readRemoteFile 分派远程文件系统读取，保留各协议自己的鉴权和连接逻辑。
func (c *cachedRemoteClient) readRemoteFile(ctx context.Context, remotePath string) ([]byte, error) {
	switch c.scheme {
	case model.SourceWebDAV:
		return c.webdav.ReadFile(ctx, remotePath)
	case model.SourceOpenList:
		return c.openlist.ReadFile(ctx, remotePath)
	case model.SourceSMB:
		return c.smb.ReadFile(ctx, remotePath)
	case model.SourceNFS:
		return c.nfs.ReadFile(ctx, remotePath)
	default:
		return nil, errors.New("unsupported remote file protocol")
	}
}

// serveCachedRemoteFile 保留原格式和文件缓存的访问时间。
func serveCachedRemoteFile(w http.ResponseWriter, r *http.Request, name, contentType string) bool {
	info, err := os.Stat(name)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false
	}
	touchCacheFile(name, info.ModTime())
	setRemoteFileHeaders(w, contentType)
	serveLocalFile(w, r, name)
	return true
}

// writeRemoteFileCache 用独立临时文件发布完整数据，避免并发写入同一个临时文件。
func (s *Server) writeRemoteFileCache(name string, data []byte) {
	if len(data) == 0 || s.cacheDir == "" {
		return
	}
	tmp, err := os.CreateTemp(s.cacheDir, ".remote-file-*.tmp")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if errors.Join(writeErr, closeErr) == nil && os.Rename(tmp.Name(), name) == nil {
		s.recordCacheWrite(int64(len(data)))
	}
}

// writeRemoteFileResponse 统一返回缓存未命中的远端文件或错误。
func writeRemoteFileResponse(w http.ResponseWriter, data []byte, contentType string, err error) {
	if err != nil {
		if errors.Is(err, mediafs.ErrNotExist) {
			http.Error(w, "remote file not found", http.StatusNotFound)
			return
		}
		http.Error(w, "fetch remote file failed", http.StatusBadGateway)
		return
	}
	setRemoteFileHeaders(w, contentType)
	_, _ = w.Write(data)
}

// setRemoteFileHeaders 为回环服务的静态文件使用固定的浏览器缓存期限。
func setRemoteFileHeaders(w http.ResponseWriter, contentType string) {
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
}

// isAllowedPath 校验请求路径是否位于已配置的本地播放源目录内，防止任意文件读取。
// 基于 Store.SourceVersion() 在内存中缓存白名单根目录，避免每张海报/字幕请求都查 SQLite 并做 AES 解密。
func (s *Server) isAllowedPath(target string) bool {
	if s.isTMDBImagePath(target) {
		return true
	}
	if s.store == nil {
		return false
	}
	roots := s.getAllowedRoots()
	cleanTarget := filepath.Clean(target)
	for _, cleanRoot := range roots {
		if cleanTarget == cleanRoot || strings.HasPrefix(cleanTarget, cleanRoot+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (s *Server) getAllowedRoots() []string {
	ver := s.store.SourceVersion()
	s.allowedMu.RLock()
	if s.allowedLoaded && s.allowedVer == ver {
		roots := s.allowedRoots
		s.allowedMu.RUnlock()
		return roots
	}
	s.allowedMu.RUnlock()

	s.allowedMu.Lock()
	defer s.allowedMu.Unlock()
	ver = s.store.SourceVersion()
	if s.allowedLoaded && s.allowedVer == ver {
		return s.allowedRoots
	}
	sources, err := s.store.ListSources()
	if err != nil {
		return s.allowedRoots
	}
	roots := make([]string, 0, len(sources))
	for _, src := range sources {
		if src.Type != model.SourceLocal {
			continue
		}
		for _, root := range src.LocalPaths {
			if cleanRoot := filepath.Clean(root); cleanRoot != "" {
				roots = append(roots, cleanRoot)
			}
		}
	}
	s.allowedRoots = roots
	s.allowedVer = ver
	s.allowedLoaded = true
	return roots
}

func detectCachedImageContentType(f *os.File) string {
	var head [4096]byte
	n, _ := f.Read(head[:])
	_, _ = f.Seek(0, io.SeekStart)
	if n <= 0 {
		return ""
	}
	return artworkContentType(head[:n])
}

// isSVGImage 通过 XML 根元素识别 SVG，让缓存命中与首次回源返回相同的图片类型。
func isSVGImage(data []byte) bool {
	head := data[:min(len(data), 4096)]
	head = bytes.TrimSpace(bytes.TrimPrefix(head, []byte{0xef, 0xbb, 0xbf}))
	if len(head) == 0 || head[0] != '<' {
		return false
	}
	decoder := xml.NewDecoder(bytes.NewReader(head))
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		if root, ok := token.(xml.StartElement); ok {
			return root.Name.Local == "svg"
		}
	}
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
	// Linux /etc/mime.types 将 .img 映射为 application/octet-stream 或 application/x-raw-disk-image，
	// 会导致 http.ServeContent 跳过文件头嗅探，WebKitGTK 直接拒绝渲染图片；此处显式按魔数识别真实图片 MIME。
	if w.Header().Get("Content-Type") == "" && strings.EqualFold(filepath.Ext(filePath), ".img") {
		if ct := detectCachedImageContentType(f); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// logRemoteImageError 限频记录远端图片回源结果，使用源 ID 关联同一播放源的日志。
func (s *Server) logRemoteImageError(sourceID string, status int, err error) {
	now := time.Now().Unix()
	prev := s.lastImgErrUnix.Load()
	if now-prev < 5 || !s.lastImgErrUnix.CompareAndSwap(prev, now) {
		return
	}
	log.Printf("[AniKino][Image] origin_failed source=%q status=%d error=%s", sourceID, status, netproxy.DiagnosticError(err))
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
