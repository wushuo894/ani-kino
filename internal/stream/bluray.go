package stream

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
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

// LocalBlurayPlaylist 只接受本实例的蓝光入口，并读取本地单片段正片的时间信息。
func (s *Server) LocalBlurayPlaylist(target string) (*bluray.Playlist, error) {
	u, err := url.Parse(target)
	if err != nil || u.User != nil || u.Scheme+"://"+u.Host != s.baseURL || u.Path != "/stream/bluray-iso" {
		return nil, errors.New("此地址不是本机蓝光播放流")
	}
	path, err := base64.RawURLEncoding.DecodeString(u.Query().Get("p"))
	if err != nil || !filepath.IsAbs(string(path)) || !strings.EqualFold(filepath.Ext(string(path)), ".iso") {
		return nil, errors.New("AVPlayer 目前只支持本地蓝光 ISO")
	}
	st, err := s.getOrOpenBlurayISO(string(path))
	if err != nil {
		return nil, err
	}
	playlist, ok := st.SingleClipPlaylist()
	if !ok || playlist.DurationSec <= 0 {
		return nil, errors.New("AVPlayer 目前只支持有明确时间轴的单片段蓝光正片")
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
	s.serveBlurayISO(w, r, string(rawBytes))
}

// serveBlurayISO 将本地或远程（SMB/NFS/WebDAV/OpenList）蓝光 ISO 的主正片以连续 HTTP Range 流喂给 libmpv。
func (s *Server) serveBlurayISO(w http.ResponseWriter, r *http.Request, isoPath string) {
	st, err := s.getOrOpenBlurayISO(isoPath)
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

func (s *Server) getOrOpenBlurayISO(isoPath string) (*bluray.Stream, error) {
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
	if mediafs.IsRemotePath(isoPath) {
		opened, err = s.openRemoteBlurayISO(isoPath)
	} else {
		opened, err = bluray.OpenLocalISO(isoPath)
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

func (s *Server) openRemoteBlurayISO(remotePath string) (*bluray.Stream, error) {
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
		r := &httpRangeReaderAt{
			fetch: func(ctx context.Context, rangeHdr string) (*http.Response, error) {
				return cli.webdav.DoRangeRequest(netproxy.PlaybackContext(ctx), remotePath, rangeHdr)
			},
		}
		return bluray.OpenISO(r, nil)
	case model.SourceOpenList:
		r := &httpRangeReaderAt{
			fetch: func(ctx context.Context, rangeHdr string) (*http.Response, error) {
				return cli.openlist.OpenStream(netproxy.PlaybackContext(ctx), remotePath, rangeHdr)
			},
		}
		return bluray.OpenISO(r, nil)
	case model.SourceSMB:
		rc, _, _, err := cli.smb.OpenSeekable(context.Background(), remotePath)
		if err != nil {
			return nil, err
		}
		return bluray.OpenISO(&syncSeekReaderAt{rc: rc}, rc)
	case model.SourceNFS:
		rc, _, _, err := cli.nfs.OpenSeekable(context.Background(), remotePath)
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
	fetch func(ctx context.Context, rangeHdr string) (*http.Response, error)
}

func (r *httpRangeReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	end := off + int64(len(p)) - 1
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := r.fetch(ctx, fmt.Sprintf("bytes=%d-%d", off, end))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		return 0, io.EOF
	}
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("remote range HTTP %d", resp.StatusCode)
	}
	n, err := io.ReadFull(resp.Body, p)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return n, io.EOF
	}
	return n, err
}
