package stream

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/source/emby"
)

const (
	probeHeadSize     int64 = 512 << 10 // 512 KiB 探测首块，1 次 RTT 同时覆盖文件总长、EBML 头与 Chapters/Tracks
	tailCacheSize     int64 = 1 << 20   // 1 MiB 尾部元数据缓存，供 FFmpeg/AVPlayer 零 RTT 读取 Cues / 尾部 moov
	prefetchChunkSize int64 = 2 << 20   // 2 MiB 每分片
	prefetchMaxChunks       = 24        // 单流滑窗最多缓存 24 片（48 MiB）
	maxProxySessions        = 4         // 最多保留 4 个并发代理会话（当前集 + 预热下一集）
)

type cachedChunk struct {
	data     []byte
	lastUsed int64
}

type inflightChunk struct {
	done chan struct{}
	data []byte
	err  error
}

type rangeProxySession struct {
	id                string
	playlistSecret    string
	localBaseURL      string
	rawURL            string
	resolvedURL       string
	contentType       string
	size              int64
	rangeOK           bool
	conns             int
	client            *http.Client
	passthroughClient *http.Client
	passthroughTr     *http.Transport
	headers           map[string]string
	useDownloadUA     bool
	onPlaybackBytes   func(int64)
	lastAccess        int64

	probeMu  sync.Mutex
	probed   bool
	headData []byte // 探测阶段一次性拉回的前 512 KiB 数据，供首字节秒吐解析容器头

	tailMu     sync.Mutex
	tailOffset int64
	tailData   []byte // 文件末尾最多 1 MiB 缓存（MKV Cues / MP4 moov），Seek 重启 0 RTT 命中

	mu       sync.Mutex
	chunks   map[int64]*cachedChunk
	inflight map[int64]*inflightChunk
	sem      chan struct{}
}

// RegisterRangeProxy 为远端 HTTP(S) 视频流注册本地多线程分片预读代理，返回回环访问 URL。
func (s *Server) RegisterRangeProxy(rawURL string, conns int, src model.MediaSource) string {
	return s.RegisterRangeProxyWithHeaders(rawURL, conns, src, nil)
}

// RegisterRangeProxyWithHeaders 为远端 HTTP(S) 视频流注册本地代理，并透传自定义上游请求头（供插件源鉴权）。
func (s *Server) RegisterRangeProxyWithHeaders(rawURL string, conns int, src model.MediaSource, headers map[string]string) string {
	return s.registerRangeProxy(rawURL, conns, src, headers, false)
}

// RegisterDownloadProxyWithHeaders 为下载通道注册本地代理，向上游透传鉴权头并强制锁定下载专用 User-Agent。
func (s *Server) RegisterDownloadProxyWithHeaders(rawURL string, conns int, src model.MediaSource, headers map[string]string) string {
	return s.registerRangeProxy(rawURL, conns, src, headers, true)
}

// registerRangeProxy 为直通及多线程预读共用同一个回源会话。
func (s *Server) registerRangeProxy(rawURL string, conns int, src model.MediaSource, headers map[string]string, useDownloadUA bool) string {
	target := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return rawURL
	}
	if strings.HasPrefix(target, s.baseURL+"/") {
		return rawURL
	}
	// 已知 MPD 直接走清单转发，避免预读时把 XML 当成视频首分片。
	if parsed, err := url.Parse(target); err == nil && !useDownloadUA && isDASHURL(parsed) {
		conns = 1
	} else if conns < 1 {
		conns = 2
	}
	if conns > 8 {
		conns = 8
	}

	var hdrCopy map[string]string
	if len(headers) > 0 {
		hdrCopy = make(map[string]string, len(headers))
		for k, v := range headers {
			if strings.TrimSpace(k) != "" && v != "" {
				hdrCopy[k] = v
			}
		}
	}

	// 相同直链可能需要不同的证书校验策略。
	skipTLS := src.SkipTLSVerifyForActiveLine()
	hashInput := fmt.Sprintf("%q|%t|%d", target, skipTLS, conns)
	if useDownloadUA {
		hashInput = "dl|" + hashInput
	}
	if len(hdrCopy) > 0 {
		hashInput = fmt.Sprintf("%s|%v", hashInput, hdrCopy)
	}
	sum := sha256.Sum256([]byte(hashInput))
	id := hex.EncodeToString(sum[:8])

	s.proxyMu.Lock()
	if s.proxySessions == nil {
		s.proxySessions = make(map[string]*rangeProxySession)
	}
	if existing, ok := s.proxySessions[id]; ok {
		existing.lastAccess = time.Now().UnixNano()
		s.proxyMu.Unlock()
		return fmt.Sprintf("%s/stream/proxy-range?id=%s", s.baseURL, url.QueryEscape(id))
	}
	// 超过会话上限时驱逐最久未使用的旧会话，防止内存堆积
	if len(s.proxySessions) >= maxProxySessions {
		var oldestID string
		var oldestTS int64
		for k, v := range s.proxySessions {
			if oldestID == "" || v.lastAccess < oldestTS {
				oldestID = k
				oldestTS = v.lastAccess
			}
		}
		if oldestID != "" {
			evicted := s.proxySessions[oldestID]
			delete(s.proxySessions, oldestID)
			if evicted != nil {
				go evicted.closeConnections()
			}
		}
	}
	httpClient := emby.BuildHTTPClient(src)
	httpClient.Timeout = 30 * time.Second
	passthroughClient := &http.Client{
		CheckRedirect: httpClient.CheckRedirect,
		Jar:           httpClient.Jar,
		Timeout:       0,
	}
	var passthroughTr *http.Transport
	if tr, ok := httpClient.Transport.(*http.Transport); ok {
		passthroughTr = tr.Clone()
		passthroughTr.ResponseHeaderTimeout = 30 * time.Second
		passthroughClient.Transport = passthroughTr
	} else {
		passthroughClient.Transport = httpClient.Transport
	}
	var onPlaybackBytes func(int64)
	if !useDownloadUA {
		onPlaybackBytes = s.recordPlaybackBytes
	}
	sess := &rangeProxySession{
		id:                id,
		playlistSecret:    rand.Text(),
		localBaseURL:      s.baseURL,
		rawURL:            target,
		conns:             conns,
		client:            httpClient,
		passthroughClient: passthroughClient,
		passthroughTr:     passthroughTr,
		headers:           hdrCopy,
		useDownloadUA:     useDownloadUA,
		onPlaybackBytes:   onPlaybackBytes,
		lastAccess:        time.Now().UnixNano(),
		chunks:            make(map[int64]*cachedChunk),
		inflight:          make(map[int64]*inflightChunk),
		sem:               make(chan struct{}, conns),
	}
	s.proxySessions[id] = sess
	s.proxyMu.Unlock()

	return fmt.Sprintf("%s/stream/proxy-range?id=%s", s.baseURL, url.QueryEscape(id))
}

// wrapPlaybackReader 仅在播放会话（非离线下载）时实时统计上游回源字节数。
func (sess *rangeProxySession) wrapPlaybackReader(r io.Reader) io.Reader {
	if sess.onPlaybackBytes == nil {
		return r
	}
	return countingReader{r: r, onAdd: sess.onPlaybackBytes}
}

// applyHeaders 转发播放头，并选用应用统一的播放或下载 User-Agent。
func (sess *rangeProxySession) applyHeaders(req *http.Request) {
	for k, v := range sess.headers {
		if !strings.EqualFold(strings.TrimSpace(k), "User-Agent") {
			req.Header.Set(k, v)
		}
	}
	sess.applyUserAgent(req)
}

// applyUserAgent 避免插件自定义头覆盖应用的 User-Agent。
func (sess *rangeProxySession) applyUserAgent(req *http.Request) {
	if sess.useDownloadUA {
		req.Header.Set("User-Agent", model.DownloadUserAgent())
	} else {
		req.Header.Set("User-Agent", model.UserAgent())
	}
}

// upstreamContext 让视频、清单子资源和外挂字幕跟随播放器开关，下载仍按全局设置回源。
func (sess *rangeProxySession) upstreamContext(ctx context.Context) context.Context {
	if sess.useDownloadUA {
		return ctx
	}
	return netproxy.PlaybackContext(ctx)
}

// closeConnections 释放会话级 HTTP 传输池空闲连接，避免连接泄漏。
func (sess *rangeProxySession) closeConnections() {
	if sess == nil {
		return
	}
	if sess.passthroughTr != nil {
		sess.passthroughTr.CloseIdleConnections()
	}
	if sess.client != nil {
		sess.client.CloseIdleConnections()
	}
}

// ClearProxySessions 释放全部 Range 预读代理会话及其分片内存缓存（用于停止播放后主动归还内存）。
func (s *Server) ClearProxySessions() {
	s.clearBlurayISOSessions()
	s.proxyMu.Lock()
	sessions := s.proxySessions
	s.proxySessions = nil
	s.proxyMu.Unlock()

	for _, sess := range sessions {
		sess.mu.Lock()
		sess.chunks = nil
		sess.mu.Unlock()
		sess.tailMu.Lock()
		sess.tailData = nil
		sess.tailMu.Unlock()
		sess.closeConnections()
	}
}

// WarmupRangeHead 只建立回源连接并读取首块，选集时即使启用多线程也不预取整片。
func (s *Server) WarmupRangeHead(ctx context.Context, proxyURL string) {
	u, err := url.Parse(proxyURL)
	if err != nil || u.Path != "/stream/proxy-range" {
		return
	}
	if session := s.rangeProxySession(u.Query().Get("id")); session != nil {
		_ = session.ensureProbed(ctx)
	}
}

// WarmupRangeProxy 后台静默预热指定代理会话的首个分片或探测头块（用于快速起播与下一集预加载）。
func (s *Server) WarmupRangeProxy(proxyURL string) {
	u, err := url.Parse(proxyURL)
	if err != nil {
		return
	}
	id := u.Query().Get("id")
	if id == "" {
		return
	}
	s.proxyMu.RLock()
	sess := s.proxySessions[id]
	s.proxyMu.RUnlock()
	if sess == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// conns == 1 时仅预热前 512 KiB 容器头并建好上游 TLS Keep-Alive 连接，不拉取 2 MiB 分片。
	if sess.conns == 1 {
		_ = sess.ensureProbed(ctx)
		return
	}
	// ensureProbed 已一次性取回前 512 KiB 首块数据，再预取第 0 片但不提前占满并发槽，
	// 避免抢占 AVPlayer/ffprobe 读取文件尾部 moov 或 Cues 索引的连接与带宽。
	if sess.ensureProbed(ctx) == nil && sess.rangeOK && sess.size > 0 {
		_, _ = sess.getChunk(ctx, 0)
	}
}

// handleProxyRange 处理播放地址及该会话签发的 HLS 子资源。
func (s *Server) handleProxyRange(w http.ResponseWriter, r *http.Request) {
	sess := s.rangeProxySession(r.URL.Query().Get("id"))
	if sess == nil {
		http.NotFound(w, r)
		return
	}

	// HLS 子资源独立回源，每个地址和重定向都按全局代理规则判断。
	if r.URL.Path != "/stream/proxy-range" {
		target := r.URL.Query().Get("url")
		sig, err := hex.DecodeString(r.URL.Query().Get("sig"))
		if target == "" || err != nil || !hmac.Equal(sig, sess.signHLSURL(target)) {
			http.NotFound(w, r)
			return
		}
		sess.passthrough(w, r, target)
		return
	}

	// 关闭多线程预读时，对带 Range 的二进制媒体请求启用头尾块内存缓存 + Keep-Alive 流式直通。
	if sess.conns == 1 {
		if sess.tryServeEdgeCache(w, r) {
			return
		}
		sess.passthrough(w, r, sess.rawURL)
		return
	}

	if err := sess.ensureProbed(r.Context()); err != nil {
		http.Error(w, "upstream probe failed", http.StatusBadGateway)
		return
	}

	// 若远端不支持 Range 或未知长度，透明透传
	if !sess.rangeOK || sess.size <= 0 {
		sess.passthrough(w, r, sess.rawURL)
		return
	}

	start, end, isRange, ok := parseByteRange(r.Header.Get("Range"), sess.size)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", sess.size))
		http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
		return
	}

	// 容器探测与 Cues 索引只需要小区间，不应排在整块视频预读后面。
	if isRange && end-start+1 <= probeHeadSize {
		if !sess.tryServeEdgeCache(w, r) {
			sess.passthrough(w, r, sess.rawURL)
		}
		return
	}

	// 若命中探测阶段已缓存的前 256 KiB 首块数据，则零等待立刻发响应头并秒吐给 libmpv，
	// 避免首帧出画被整片 2 MiB 阻塞；未命中首块时再等待对应分片就绪。
	headLen := int64(len(sess.headData))
	if r.Method != http.MethodHead && start >= headLen {
		if _, err := sess.getChunk(r.Context(), start/prefetchChunkSize); err != nil {
			http.Error(w, "upstream range failed", http.StatusBadGateway)
			return
		}
	}
	ct := sess.contentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Accept-Ranges", "bytes")
	length := end - start + 1
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	if isRange {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, sess.size))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	if r.Method == http.MethodHead {
		return
	}

	pos := start
	// 先零延迟吐出探测首块数据，剩余区间由当前分片优先读取
	if pos < headLen {
		headEnd := headLen - 1
		if end < headEnd {
			headEnd = end
		}
		if _, err := w.Write(sess.headData[pos : headEnd+1]); err != nil {
			return
		}
		pos = headEnd + 1
	}
	for pos <= end {
		if r.Context().Err() != nil {
			return
		}
		chunkIdx := pos / prefetchChunkSize
		data, err := sess.getChunk(r.Context(), chunkIdx)
		if err != nil {
			return
		}
		// 当前片已就绪，再发起后续预读，避免抢占首片连接。
		sess.prefetchAhead(chunkIdx, end/prefetchChunkSize)
		offsetInChunk := pos - chunkIdx*prefetchChunkSize
		if offsetInChunk >= int64(len(data)) {
			return
		}
		remain := end - pos + 1
		avail := int64(len(data)) - offsetInChunk
		toWrite := avail
		if remain < toWrite {
			toWrite = remain
		}
		if _, err := w.Write(data[offsetInChunk : offsetInChunk+toWrite]); err != nil {
			return
		}
		pos += toWrite
	}
}

// rangeProxySession 查找有效播放会话，并刷新本机代理会话的访问时间。
func (s *Server) rangeProxySession(id string) *rangeProxySession {
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	sess := s.proxySessions[id]
	if sess != nil {
		sess.lastAccess = time.Now().UnixNano()
	}
	return sess
}

// ensureProbed 只复用成功结果。取消、超时或临时 HTTP 错误允许后续请求重新探测。
func (sess *rangeProxySession) ensureProbed(ctx context.Context) error {
	sess.probeMu.Lock()
	defer sess.probeMu.Unlock()
	if sess.probed {
		return nil
	}
	probeStarted := time.Now()
	req, err := http.NewRequestWithContext(sess.upstreamContext(ctx), http.MethodGet, sess.rawURL, nil)
	if err != nil {
		return err
	}
	sess.applyHeaders(req)
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", probeHeadSize-1))
	resp, err := sess.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// 部分服务器声明支持 Range 却始终返回完整文件，只对实际返回起始于 0 的合法前缀区间开启预读。
	if resp.StatusCode == http.StatusPartialContent && !isHLSPlaylist(resp) && !isDASHManifest(resp) {
		header := resp.Header.Get("Content-Range")
		gotStart, gotEnd, total, ok := netproxy.ParseContentRange(header)
		wantEnd := probeHeadSize - 1
		if total > 0 && total-1 < wantEnd {
			wantEnd = total - 1
		}
		if ok && gotStart == 0 && gotEnd >= 0 && gotEnd <= wantEnd && total > gotEnd {
			head, rErr := io.ReadAll(io.LimitReader(sess.wrapPlaybackReader(resp.Body), gotEnd+1))
			if rErr == nil && int64(len(head)) == gotEnd+1 {
				sess.size = total
				sess.rangeOK = true
				sess.headData = head
				// 若整文件已完整读回，直接填满 chunk 0，免除后续重复请求
				if total <= gotEnd+1 {
					sess.mu.Lock()
					if sess.chunks == nil {
						sess.chunks = make(map[int64]*cachedChunk)
					}
					sess.chunks[0] = &cachedChunk{data: head, lastUsed: time.Now().UnixNano()}
					sess.mu.Unlock()
				}
			}
		}
	}
	sess.resolvedURL = resp.Request.URL.String()
	sess.contentType = resp.Header.Get("Content-Type")
	// 每个已探测的会话记录一次实际并发与回源 Range 能力，不输出 URL 或鉴权头。
	log.Printf("[AniKino][Stream] Range 探测：status=%d supported=%t connections=%d prefixBytes=%d elapsedMs=%d",
		resp.StatusCode, sess.rangeOK, sess.conns, len(sess.headData), time.Since(probeStarted).Milliseconds())
	sess.probed = true
	return nil
}

// validContentRange 同时验证区间和资源总长，避免不同版本的数据拼接。
func validContentRange(header string, start, end, total int64) bool {
	gotStart, gotEnd, gotTotal, ok := netproxy.ParseContentRange(header)
	return ok && gotStart == start && gotEnd == end && gotTotal == total
}

// prefetchAhead 在当前 HTTP 请求范围内预读，避免索引请求触发后续大块下载。
func (sess *rangeProxySession) prefetchAhead(currentIdx, lastRequestedIdx int64) {
	maxIdx := min((sess.size-1)/prefetchChunkSize, lastRequestedIdx)
	for i := int64(1); i <= int64(sess.conns); i++ {
		nextIdx := currentIdx + i
		if nextIdx > maxIdx {
			break
		}
		sess.mu.Lock()
		_, cached := sess.chunks[nextIdx]
		_, loading := sess.inflight[nextIdx]
		sess.mu.Unlock()
		if cached || loading {
			continue
		}
		go func(idx int64) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, _ = sess.getChunk(ctx, idx)
		}(nextIdx)
	}
}

func (sess *rangeProxySession) getChunk(ctx context.Context, idx int64) ([]byte, error) {
	sess.mu.Lock()
	if c, ok := sess.chunks[idx]; ok {
		c.lastUsed = time.Now().UnixNano()
		data := c.data
		sess.mu.Unlock()
		return data, nil
	}
	if inf, ok := sess.inflight[idx]; ok {
		sess.mu.Unlock()
		select {
		case <-inf.done:
			return inf.data, inf.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	inf := &inflightChunk{done: make(chan struct{})}
	sess.inflight[idx] = inf
	sess.mu.Unlock()

	data, err := sess.fetchChunk(ctx, idx)

	sess.mu.Lock()
	inf.data = data
	inf.err = err
	close(inf.done)
	delete(sess.inflight, idx)
	if err == nil && len(data) > 0 && sess.chunks != nil {
		sess.chunks[idx] = &cachedChunk{
			data:     data,
			lastUsed: time.Now().UnixNano(),
		}
		sess.evictIfNeededLocked()
	}
	sess.mu.Unlock()
	return data, err
}

func (sess *rangeProxySession) fetchChunk(ctx context.Context, idx int64) ([]byte, error) {
	select {
	case sess.sem <- struct{}{}:
		defer func() { <-sess.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	start := idx * prefetchChunkSize
	end := start + prefetchChunkSize - 1
	if end >= sess.size {
		end = sess.size - 1
	}

	// 第 0 片仅下载探测前缀之后的字节，仍按完整分片缓存和寻址。
	var prefix []byte
	if idx == 0 {
		prefix = sess.headData
		start = int64(len(prefix))
		if start > end {
			return prefix, nil
		}
	}
	target := sess.resolvedURL
	if target == "" || !samePlaybackOrigin(sess.rawURL, target) {
		target = sess.rawURL
	}
	req, err := http.NewRequestWithContext(sess.upstreamContext(ctx), http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	sess.applyHeaders(req)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))

	resp, err := sess.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || !validContentRange(resp.Header.Get("Content-Range"), start, end, sess.size) {
		return nil, fmt.Errorf("分片 %d 返回区间不匹配（HTTP %d）", idx, resp.StatusCode)
	}
	size := end - start + 1
	data := make([]byte, int64(len(prefix))+size)
	copy(data, prefix)
	body := sess.wrapPlaybackReader(resp.Body)
	if _, err := io.ReadFull(body, data[len(prefix):]); err != nil {
		return nil, fmt.Errorf("分片 %d 长度不匹配: %w", idx, err)
	}
	// 对没有 Content-Length 的响应也保留超长分片检查。
	if n, err := body.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		return nil, fmt.Errorf("分片 %d 响应长度异常", idx)
	}
	return data, nil
}

func (sess *rangeProxySession) evictIfNeededLocked() {
	for len(sess.chunks) > prefetchMaxChunks {
		var oldestIdx int64 = -1
		var oldestTS int64
		for k, v := range sess.chunks {
			if oldestIdx == -1 || v.lastUsed < oldestTS {
				oldestIdx = k
				oldestTS = v.lastUsed
			}
		}
		if oldestIdx >= 0 {
			delete(sess.chunks, oldestIdx)
		} else {
			break
		}
	}
}

// passthrough 保留播放器的 Range 请求，并将播放清单中的子地址导回本地代理。
func (sess *rangeProxySession) passthrough(w http.ResponseWriter, r *http.Request, target string) {
	req, err := http.NewRequestWithContext(sess.upstreamContext(r.Context()), r.Method, target, nil)
	if err != nil {
		http.Error(w, "bad url", http.StatusBadGateway)
		return
	}
	// 播放清单可以引用第三方服务，只向同源地址发送播放鉴权头。
	origin, _ := url.Parse(sess.rawURL)
	if origin != nil && origin.Scheme == req.URL.Scheme && strings.EqualFold(origin.Host, req.URL.Host) {
		sess.applyHeaders(req)
	} else {
		sess.applyUserAgent(req)
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	// 透传长视频复用会话级 Keep-Alive 传输池，保留响应头超时与下游取消。
	client := sess.passthroughClient
	if client == nil {
		c := *sess.client
		c.Timeout = 0
		client = &c
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	dash := isDASHManifest(resp)
	if sess.playlistSecret != "" && !sess.useDownloadUA &&
		(resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) &&
		((r.Method == http.MethodGet && (isHLSPlaylist(resp) || dash)) || (r.Method == http.MethodHead && dash)) {
		if r.Method == http.MethodHead {
			// 清单重写会改变长度，不向播放器提供上游清单的字节数。
			w.Header().Set("Content-Type", dashContentType)
			return
		}
		// 对清单读取完整响应，改写后以新的长度返回。
		if resp.StatusCode == http.StatusPartialContent {
			_ = resp.Body.Close()
			req.Header.Del("Range")
			resp, err = client.Do(req)
			if err != nil {
				http.Error(w, "upstream playlist failed", http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				w.WriteHeader(resp.StatusCode)
				return
			}
		}
		contentType := "application/vnd.apple.mpegurl"
		rewrite := sess.rewriteHLSPlaylist
		if isDASHManifest(resp) {
			contentType = dashContentType
			rewrite = sess.rewriteDASHManifest
		}
		playlist, err := rewrite(resp)
		if err != nil {
			http.Error(w, "upstream playlist failed", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(playlist)
		return
	}
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, sess.wrapPlaybackReader(resp.Body))
	}
}

// isManifestURLPath 判断原始目标 URL 是否显式指向 HLS / DASH 清单，清单请求不走二进制头尾缓存。
func isManifestURLPath(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	lower := strings.ToLower(u.Path)
	return strings.HasSuffix(lower, ".m3u8") || strings.HasSuffix(lower, ".mpd") || isDASHURL(u)
}

// ensureTailCached 只拉取播放器实际请求的尾部区间，避免读取索引前多等整块 1 MiB。
func (sess *rangeProxySession) ensureTailCached(ctx context.Context, start, end int64) ([]byte, int64, bool) {
	if !sess.rangeOK || sess.size <= 0 {
		return nil, 0, false
	}
	sess.tailMu.Lock()
	defer sess.tailMu.Unlock()
	if len(sess.tailData) > 0 && start >= sess.tailOffset && end < sess.tailOffset+int64(len(sess.tailData)) {
		return sess.tailData, sess.tailOffset, true
	}
	headLen := int64(len(sess.headData))
	if sess.size <= headLen {
		sess.tailOffset = 0
		sess.tailData = sess.headData
		return sess.tailData, 0, true
	}
	target := sess.resolvedURL
	if target == "" || !samePlaybackOrigin(sess.rawURL, target) {
		target = sess.rawURL
	}
	req, err := http.NewRequestWithContext(sess.upstreamContext(ctx), http.MethodGet, target, nil)
	if err != nil {
		return nil, 0, false
	}
	sess.applyHeaders(req)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	started := time.Now()
	resp, err := sess.client.Do(req)
	if err != nil {
		return nil, 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || !validContentRange(resp.Header.Get("Content-Range"), start, end, sess.size) {
		return nil, 0, false
	}
	wantLen := end - start + 1
	buf := make([]byte, wantLen)
	if _, err := io.ReadFull(sess.wrapPlaybackReader(resp.Body), buf); err != nil {
		return nil, 0, false
	}
	if elapsed := time.Since(started); elapsed >= 250*time.Millisecond {
		log.Printf("[AniKino][Stream] 读取尾部索引区间：bytes=%d elapsedMs=%d", wantLen, elapsed.Milliseconds())
	}
	sess.tailOffset = start
	sess.tailData = buf
	return sess.tailData, sess.tailOffset, true
}

// tryServeEdgeCache 在单连接模式下为容器首块（512 KiB）与尾块（1 MiB）提供零 RTT 内存直出，
// 跨越缓存的请求先验证上游续传区间，再合并响应，避免播放器收到截断的 206。
func (sess *rangeProxySession) tryServeEdgeCache(w http.ResponseWriter, r *http.Request) bool {
	if sess.useDownloadUA || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		return false
	}
	rangeHdr := r.Header.Get("Range")
	if rangeHdr == "" || isManifestURLPath(sess.rawURL) {
		return false
	}
	if err := sess.ensureProbed(r.Context()); err != nil || !sess.rangeOK || sess.size <= 0 {
		return false
	}
	start, end, isRange, ok := parseByteRange(rangeHdr, sess.size)
	if !ok || !isRange {
		return false
	}
	ct := sess.contentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	headLen := int64(len(sess.headData))

	// 1. 请求区间完全命中首块内存缓存（如 probeMKVEBML 或 FFmpeg 读取头部）
	if headLen > 0 && end < headLen {
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, sess.size))
		w.WriteHeader(http.StatusPartialContent)
		if r.Method != http.MethodHead {
			_, _ = w.Write(sess.headData[start : end+1])
		}
		return true
	}

	// 2. 请求落在末尾 1 MiB 以内（如 FFmpeg 读取 MKV Cues 索引或 AVPlayer 读取尾部 moov）
	tailWindowStart := sess.size - tailCacheSize
	if tailWindowStart < 0 {
		tailWindowStart = 0
	}
	if start >= tailWindowStart {
		if r.Method == http.MethodHead {
			// 大小已由前置探测确认，HEAD 无需回源读取尾块正文。
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, sess.size))
			w.WriteHeader(http.StatusPartialContent)
			return true
		}
		if tailBuf, tailOff, tOK := sess.ensureTailCached(r.Context(), start, end); tOK {
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, sess.size))
			w.WriteHeader(http.StatusPartialContent)
			if r.Method != http.MethodHead {
				_, _ = w.Write(tailBuf[start-tailOff : end-tailOff+1])
			}
			return true
		}
	}

	// 3. 缓存只覆盖请求的一部分时，确认余段可用后才承诺完整的 Content-Length。
	if headLen > 0 && start < headLen && end >= headLen {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, sess.size))
			w.WriteHeader(http.StatusPartialContent)
			return true
		}
		if r.Context().Err() != nil {
			return true
		}
		target := sess.resolvedURL
		if target == "" || !samePlaybackOrigin(sess.rawURL, target) {
			target = sess.rawURL
		}
		req, err := http.NewRequestWithContext(sess.upstreamContext(r.Context()), http.MethodGet, target, nil)
		if err != nil {
			return false
		}
		sess.applyHeaders(req)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", headLen, end))
		client := sess.passthroughClient
		if client == nil {
			client = sess.client
		}
		resp, err := client.Do(req)
		if err != nil {
			if r.Context().Err() != nil {
				return true
			}
			log.Printf("[AniKino][Stream] 缓存续传请求失败，重新请求原区间：cause=%s", netproxy.DiagnosticError(err))
			return false
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusPartialContent || !validContentRange(resp.Header.Get("Content-Range"), headLen, end, sess.size) {
			log.Printf("[AniKino][Stream] 缓存续传区间不匹配，重新请求原区间：status=%d", resp.StatusCode)
			return false
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, sess.size))
		w.WriteHeader(http.StatusPartialContent)
		if _, err := w.Write(sess.headData[start:headLen]); err == nil {
			if _, err := io.CopyN(w, sess.wrapPlaybackReader(resp.Body), end-headLen+1); err != nil && r.Context().Err() == nil {
				log.Printf("[AniKino][Stream] 缓存续传中断：cause=%s", netproxy.DiagnosticError(err))
			}
		}
		return true
	}

	return false
}

// samePlaybackOrigin 防止把原站鉴权头主动发送到探测得到的跨站跳转地址。
func samePlaybackOrigin(first, second string) bool {
	a, errA := url.Parse(first)
	b, errB := url.Parse(second)
	return errA == nil && errB == nil && a.Scheme == b.Scheme && strings.EqualFold(a.Host, b.Host)
}

func parseByteRange(header string, size int64) (start, end int64, isRange, ok bool) {
	if header == "" {
		return 0, size - 1, false, true
	}
	if !strings.HasPrefix(header, "bytes=") {
		return 0, 0, false, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, "bytes="))
	if comma := strings.Index(spec, ","); comma >= 0 {
		spec = spec[:comma]
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false, false
	}
	if parts[0] == "" {
		suffix, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false, false
		}
		if suffix > size {
			suffix = size
		}
		return size - suffix, size - 1, true, true
	}
	s, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || s < 0 || s >= size {
		return 0, 0, false, false
	}
	if parts[1] == "" {
		return s, size - 1, true, true
	}
	e, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || e < s {
		return 0, 0, false, false
	}
	if e >= size {
		e = size - 1
	}
	return s, e, true, true
}
