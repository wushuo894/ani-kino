package stream

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/bluray"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// BlurayISOURL 将本地或远程蓝光 .iso 路径包装为本机可任意 Range 拖动的视频流 URL。
func (s *Server) BlurayISOURL(isoPath string) string {
	if strings.TrimSpace(isoPath) == "" {
		return ""
	}
	encoded := base64.RawURLEncoding.EncodeToString([]byte(isoPath))
	return fmt.Sprintf("%s/stream/bluray-iso?p=%s", s.baseURL, url.QueryEscape(encoded))
}

// BlurayPlaylist 只接受本实例的蓝光入口，读取本地或远程的正片播放列表。
func (s *Server) BlurayPlaylist(ctx context.Context, target string) (*bluray.Playlist, error) {
	u, err := url.Parse(target)
	if err != nil || u.User != nil || u.Scheme+"://"+u.Host != s.baseURL || u.Path != "/stream/bluray-iso" {
		return nil, errors.New("此地址不是本机蓝光播放流")
	}
	raw, err := base64.RawURLEncoding.DecodeString(u.Query().Get("p"))
	isoPath := string(raw)
	if err != nil || !(s.isoRangeProxy(isoPath) != nil ||
		((filepath.IsAbs(isoPath) || mediafs.IsRemotePath(isoPath)) && strings.EqualFold(filepath.Ext(isoPath), ".iso"))) {
		return nil, errors.New("无效或已失效的蓝光 ISO 来源")
	}
	st, err := s.getOrOpenBlurayISO(ctx, isoPath)
	if err != nil {
		return nil, err
	}
	playlist, ok := st.TimedPlaylist()
	if !ok {
		return nil, errors.New("蓝光正片播放列表不完整或缺少有效的片段时间")
	}
	return playlist, nil
}

// handleBlurayISO 处理 /stream/bluray-iso?p=<base64(path)> 蓝光 ISO 播放流请求。
func (s *Server) handleBlurayISO(w http.ResponseWriter, r *http.Request) {
	encoded := r.URL.Query().Get("p")
	if encoded == "" {
		http.NotFound(w, r)
		return
	}
	rawBytes, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(rawBytes) == 0 {
		http.Error(w, "invalid iso path", http.StatusBadRequest)
		return
	}
	if r.URL.Query().Has("concat") || r.URL.Query().Has("clip") {
		s.serveTimedBluray(w, r)
		return
	}
	s.serveBlurayISO(w, r, string(rawBytes))
}

// seekThumbFrameAt 将蓝光正片时间映射到当前剪辑，复用播放用的裁剪清单和解码预卷。
func (s *Server) seekThumbFrameAt(ctx context.Context, target string, sec int) (seekThumbFrame, string) {
	frame := seekThumbFrame{target: target, sec: float64(sec)}
	u, err := url.Parse(target)
	if err != nil || u.Scheme+"://"+u.Host != s.baseURL || u.Path != "/stream/bluray-iso" {
		return frame, target
	}
	playlist, err := s.BlurayPlaylist(ctx, target)
	if err != nil {
		return frame, target
	}
	windows := playlist.ReadWindows(float64(sec))
	if len(windows) == 0 {
		return frame, target
	}
	q := u.Query()
	q.Set("clip", strconv.Itoa(windows[0].Clip))
	u.RawQuery = q.Encode()
	probeTarget := u.String()
	q.Del("clip")
	q.Set("concat", strconv.Itoa(sec))
	u.RawQuery = q.Encode()
	return seekThumbFrame{target: u.String(), sec: windows[0].Preroll, concat: true}, probeTarget
}

// serveTimedBluray 提供 FFmpeg 用的裁剪清单和逐段 Range 读取入口。
func (s *Server) serveTimedBluray(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	target := s.baseURL + "/stream/bluray-iso?" + url.Values{"p": {query.Get("p")}}.Encode()
	playlist, err := s.BlurayPlaylist(r.Context(), target)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if query.Has("clip") {
		index, err := strconv.Atoi(query.Get("clip"))
		if err != nil || index < 0 || index >= len(playlist.Items) {
			http.NotFound(w, r)
			return
		}
		raw, _ := base64.RawURLEncoding.DecodeString(query.Get("p"))
		st, err := s.getOrOpenBlurayISO(r.Context(), string(raw))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		reader, ok := st.ClipReader(index)
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "video/mp2t")
		http.ServeContent(w, r, "clip.m2ts", time.Time{}, reader)
		return
	}
	start, err := strconv.ParseFloat(query.Get("concat"), 64)
	if err != nil || math.IsNaN(start) || math.IsInf(start, 0) || start < 0 || start >= playlist.DurationSec {
		http.Error(w, "无效的蓝光正片起点", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, bluray.ConcatManifest(playlist.ReadWindows(start), func(index int) string {
		return target + "&clip=" + strconv.Itoa(index)
	}))
}

// serveBlurayISO 将本地或远程蓝光 ISO 的主正片暴露为支持 HTTP Range 的 M2TS 流。
func (s *Server) serveBlurayISO(w http.ResponseWriter, r *http.Request, isoPath string) {
	st, err := s.getOrOpenBlurayISO(r.Context(), isoPath)
	if err != nil {
		log.Printf("[BlurayISO] 打开蓝光 ISO 失败 (%s): %v", isoPath, err)
		http.Error(w, "open bluray iso failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	// 克隆独立游标，支持 libmpv 并发 Range 请求与多次拖动而不重复解析 UDF/MPLS
	clone := st.Clone()
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(w, r, "bluray.m2ts", time.Time{}, clone)
}

// getOrOpenBlurayISO 缓存已解析的正片，供探测和后续分片请求共享。
func (s *Server) getOrOpenBlurayISO(ctx context.Context, isoPath string) (*bluray.Stream, error) {
	s.isoMu.Lock()
	if s.isoStreams != nil {
		if existing, ok := s.isoStreams[isoPath]; ok {
			s.isoMu.Unlock()
			return existing, nil
		}
	}
	s.isoMu.Unlock()

	var (
		opened *bluray.Stream
		err    error
	)
	switch {
	case mediafs.IsRemotePath(isoPath):
		opened, err = s.openRemoteBlurayISO(ctx, isoPath)
	case filepath.IsAbs(isoPath):
		opened, err = bluray.OpenLocalISO(isoPath)
	default:
		sess := s.isoRangeProxy(isoPath)
		if sess == nil {
			return nil, errors.New("远程 ISO 流未注册或已失效")
		}
		opened, err = openHTTPBlurayISO(ctx, func(ctx context.Context, rng string) (*http.Response, error) {
			req, err := http.NewRequestWithContext(sess.upstreamContext(ctx), http.MethodGet, sess.rawURL, nil)
			if err != nil {
				return nil, err
			}
			sess.applyHeaders(req)
			req.Header.Set("Range", rng)
			return sess.passthroughClient.Do(req)
		})
	}
	if err != nil {
		return nil, err
	}

	log.Printf("[BlurayISO] 解析完成：%s -> 主播放列表 %s（大小 %.1f MB，时长 %.0fs）",
		filepath.Base(isoPath), opened.PlaylistName(), float64(opened.Size())/(1024*1024), opened.DurationSec())

	s.isoMu.Lock()
	if s.isoStreams == nil {
		s.isoStreams = make(map[string]*bluray.Stream)
	}
	// 仅保留最近少量活跃蓝光会话，防止长时间占用文件句柄
	if len(s.isoStreams) >= 4 {
		for k, v := range s.isoStreams {
			_ = v.Close()
			delete(s.isoStreams, k)
			break
		}
	}
	if prev, ok := s.isoStreams[isoPath]; ok {
		s.isoMu.Unlock()
		_ = opened.Close()
		return prev, nil
	}
	s.isoStreams[isoPath] = opened
	s.isoMu.Unlock()
	return opened, nil
}

// isoRangeProxy 只接受流服务自己签发的 Range 代理入口，复用该播放会话的鉴权与回源设置。
func (s *Server) isoRangeProxy(target string) *rangeProxySession {
	u, err := url.Parse(target)
	if err != nil || u.User != nil || u.Scheme+"://"+u.Host != s.baseURL || u.Path != "/stream/proxy-range" {
		return nil
	}
	return s.rangeProxySession(u.Query().Get("id"))
}

// clearBlurayISOSessions 关闭并释放全部已挂载的蓝光 ISO 句柄。
func (s *Server) clearBlurayISOSessions() {
	s.isoMu.Lock()
	old := s.isoStreams
	s.isoStreams = nil
	s.isoMu.Unlock()
	for _, st := range old {
		if st != nil {
			_ = st.Close()
		}
	}
}

// openRemoteBlurayISO 通过已配置的远程目录按需读取镜像。
func (s *Server) openRemoteBlurayISO(ctx context.Context, remotePath string) (*bluray.Stream, error) {
	scheme, sourceID, _, ok := mediafs.ParseRemotePath(remotePath)
	if !ok {
		return nil, errors.New("无效的远程 ISO 路径")
	}
	cli, err := s.getRemoteClient(scheme, sourceID)
	if err != nil {
		return nil, err
	}
	switch scheme {
	case model.SourceWebDAV:
		return openHTTPBlurayISO(ctx, func(ctx context.Context, rangeHdr string) (*http.Response, error) {
			return cli.webdav.DoRangeRequest(netproxy.PlaybackContext(ctx), remotePath, rangeHdr)
		})
	case model.SourceOpenList:
		return openHTTPBlurayISO(ctx, func(ctx context.Context, rangeHdr string) (*http.Response, error) {
			return cli.openlist.OpenStream(netproxy.PlaybackContext(ctx), remotePath, rangeHdr)
		})
	case model.SourceSMB:
		rc, _, _, err := cli.smb.OpenSeekable(ctx, remotePath)
		if err != nil {
			return nil, err
		}
		return bluray.OpenISO(&syncSeekReaderAt{rc: rc}, rc)
	case model.SourceNFS:
		rc, _, _, err := cli.nfs.OpenSeekable(ctx, remotePath)
		if err != nil {
			return nil, err
		}
		return bluray.OpenISO(&syncSeekReaderAt{rc: rc}, rc)
	default:
		return nil, fmt.Errorf("暂不支持 %s 协议的蓝光 ISO", scheme)
	}
}

// syncSeekReaderAt 将 SMB/NFS 返回的 io.ReadSeekCloser 包装为并发安全的 io.ReaderAt。
type syncSeekReaderAt struct {
	mu sync.Mutex
	rc io.ReadSeekCloser
}

func (r *syncSeekReaderAt) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.rc.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(r.rc, p)
}

// httpRangeReaderAt 将支持 HTTP Range 的 WebDAV / OpenList 直链适配为 io.ReaderAt。
type httpRangeReaderAt struct {
	parent context.Context
	fetch  func(ctx context.Context, rangeHdr string) (*http.Response, error)
}

// openHTTPBlurayISO 让镜像解析跟随起播取消，解析完成后流请求使用各自的读取超时。
func openHTTPBlurayISO(ctx context.Context, fetch func(context.Context, string) (*http.Response, error)) (*bluray.Stream, error) {
	r := &httpRangeReaderAt{parent: ctx, fetch: fetch}
	st, err := bluray.OpenISO(r, nil)
	r.parent = context.Background()
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return st, err
}

// ReadAt 校验服务端实际返回的区间，防止把忽略 Range 的响应当成镜像中间的数据。
func (r *httpRangeReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	end := off + int64(len(p)) - 1
	ctx, cancel := context.WithTimeout(r.parent, 30*time.Second)
	defer cancel()

	resp, err := r.fetch(ctx, fmt.Sprintf("bytes=%d-%d", off, end))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		return 0, io.EOF
	}
	if resp.StatusCode == http.StatusOK {
		return 0, errors.New("远程蓝光 ISO 需要服务端支持 HTTP Range")
	}
	if resp.StatusCode != http.StatusPartialContent {
		return 0, fmt.Errorf("remote range HTTP %d", resp.StatusCode)
	}
	var first, last int64
	if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/", &first, &last); err != nil || first != off || last < first || last > end {
		return 0, errors.New("远程 ISO 返回了不匹配的字节范围")
	}
	n, err := io.ReadFull(resp.Body, p)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return n, io.EOF
	}
	return n, err
}
