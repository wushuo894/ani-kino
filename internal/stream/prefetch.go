package stream

import (
	"context"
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
	"github.com/wushuo894/ani-kino/internal/source/emby"
)

const (
	probeHeadSize     int64 = 256 << 10 // 256 KiB 探测首块，1 次 RTT 同时拿到文件总长与容器头数据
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
	id          string
	rawURL      string
	resolvedURL string
	contentType string
	size        int64
	rangeOK     bool
	conns         int
	client        *http.Client
	headers       map[string]string
	useDownloadUA bool
	lastAccess    int64

	probeMu  sync.Mutex
	probed   bool
	headData []byte // 探测阶段一次性拉回的前 256 KiB 数据，供 libmpv 首字节秒吐解析容器头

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

func (s *Server) registerRangeProxy(rawURL string, conns int, src model.MediaSource, headers map[string]string, useDownloadUA bool) string {
	target := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return rawURL
	}
	if strings.HasPrefix(target, s.baseURL) {
		return rawURL
	}
	if conns < 1 {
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

	// 相同直链可能通过不同线路使用不同代理或证书策略。
	proxyURL, skipTLS := src.ActiveLineNetworkOptions()
	hashInput := fmt.Sprintf("%q|%q|%t|%d", target, proxyURL, skipTLS, conns)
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
			delete(s.proxySessions, oldestID)
		}
	}
	httpClient := emby.BuildHTTPClient(src)
	httpClient.Timeout = 30 * time.Second
	sess := &rangeProxySession{
		id:            id,
		rawURL:        target,
		conns:         conns,
		client:        httpClient,
		headers:       hdrCopy,
		useDownloadUA: useDownloadUA,
		lastAccess:    time.Now().UnixNano(),
		chunks:        make(map[int64]*cachedChunk),
		inflight:      make(map[int64]*inflightChunk),
		sem:           make(chan struct{}, conns),
	}
	s.proxySessions[id] = sess
	s.proxyMu.Unlock()

	return fmt.Sprintf("%s/stream/proxy-range?id=%s", s.baseURL, url.QueryEscape(id))
}

func (sess *rangeProxySession) applyHeaders(req *http.Request) {
	for k, v := range sess.headers {
		if strings.EqualFold(strings.TrimSpace(k), "User-Agent") {
			continue
		}
		req.Header.Set(k, v)
	}
	// 强制锁定宿主 User-Agent（下载通道使用独立 DownloadUserAgent），禁止插件自定义请求头覆盖 UA
	if sess.useDownloadUA {
		req.Header.Set("User-Agent", model.DownloadUserAgent())
	} else {
		req.Header.Set("User-Agent", model.UserAgent())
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
	}
}

// WarmupRangeProxy 后台静默预热指定代理会话的首个分片（用于下一集预加载）。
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
	// ensureProbed 已一次性取回前 256 KiB 首块数据，随后异步预读后续分片即可秒吐首帧
	if sess.ensureProbed(ctx) == nil && sess.rangeOK && sess.size > 0 {
		// 先取齐首片，再让后续预读占用连接，播放器可复用在途请求。
		if _, err := sess.getChunk(ctx, 0); err == nil {
			sess.prefetchAhead(0)
		}
	}
}

func (s *Server) handleProxyRange(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.NotFound(w, r)
		return
	}
	s.proxyMu.RLock()
	sess := s.proxySessions[id]
	s.proxyMu.RUnlock()
	if sess == nil {
		http.NotFound(w, r)
		return
	}
	s.proxyMu.Lock()
	sess.lastAccess = time.Now().UnixNano()
	s.proxyMu.Unlock()

	if err := sess.ensureProbed(r.Context()); err != nil {
		http.Error(w, "upstream probe failed", http.StatusBadGateway)
		return
	}

	// 若远端不支持 Range 或未知长度，透明透传
	if !sess.rangeOK || sess.size <= 0 {
		sess.passthrough(w, r)
		return
	}

	start, end, isRange, ok := parseByteRange(r.Header.Get("Range"), sess.size)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", sess.size))
		http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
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
		sess.prefetchAhead(chunkIdx)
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

// ensureProbed 只复用成功结果。取消、超时或临时 HTTP 错误允许后续请求重新探测。
func (sess *rangeProxySession) ensureProbed(ctx context.Context) error {
	sess.probeMu.Lock()
	defer sess.probeMu.Unlock()
	if sess.probed {
		return nil
	}
	probeStarted := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sess.rawURL, nil)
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
	if resp.StatusCode == http.StatusPartialContent {
		header := resp.Header.Get("Content-Range")
		gotStart, gotEnd, total, ok := parseContentRange(header)
		wantEnd := probeHeadSize - 1
		if total > 0 && total-1 < wantEnd {
			wantEnd = total - 1
		}
		if ok && gotStart == 0 && gotEnd >= 0 && gotEnd <= wantEnd && total > gotEnd {
			head, rErr := io.ReadAll(io.LimitReader(resp.Body, gotEnd+1))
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

// parseContentRange 解析 "bytes start-end/total" 响应头。
func parseContentRange(header string) (start, end, total int64, ok bool) {
	s := strings.TrimSpace(header)
	if len(s) < 6 || !strings.EqualFold(s[:6], "bytes ") {
		return 0, 0, 0, false
	}
	body := strings.TrimSpace(s[6:])
	slash := strings.IndexByte(body, '/')
	if slash <= 0 {
		return 0, 0, 0, false
	}
	tot, err := strconv.ParseInt(strings.TrimSpace(body[slash+1:]), 10, 64)
	if err != nil || tot <= 0 {
		return 0, 0, 0, false
	}
	rng := strings.TrimSpace(body[:slash])
	dash := strings.IndexByte(rng, '-')
	if dash <= 0 {
		return 0, 0, 0, false
	}
	st, err1 := strconv.ParseInt(strings.TrimSpace(rng[:dash]), 10, 64)
	en, err2 := strconv.ParseInt(strings.TrimSpace(rng[dash+1:]), 10, 64)
	if err1 != nil || err2 != nil || st < 0 || en < st {
		return 0, 0, 0, false
	}
	return st, en, tot, true
}

// validContentRange 同时验证区间和资源总长，避免不同版本的数据拼接。
func validContentRange(header string, start, end, total int64) bool {
	return strings.EqualFold(strings.TrimSpace(header), fmt.Sprintf("bytes %d-%d/%d", start, end, total))
}

func (sess *rangeProxySession) prefetchAhead(currentIdx int64) {
	maxIdx := (sess.size - 1) / prefetchChunkSize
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
	if target == "" {
		target = sess.rawURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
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
	if _, err := io.ReadFull(resp.Body, data[len(prefix):]); err != nil {
		return nil, fmt.Errorf("分片 %d 长度不匹配: %w", idx, err)
	}
	// 对没有 Content-Length 的响应也保留超长分片检查。
	if n, err := resp.Body.Read(make([]byte, 1)); n != 0 || err != io.EOF {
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

func (sess *rangeProxySession) passthrough(w http.ResponseWriter, r *http.Request) {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, sess.rawURL, nil)
	if err != nil {
		http.Error(w, "bad url", http.StatusBadGateway)
		return
	}
	sess.applyHeaders(req)
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	// 透传长视频不能沿用分片的整体截止时间；保留响应头超时与下游取消。
	client := *sess.client
	client.Timeout = 0
	if tr, ok := client.Transport.(*http.Transport); ok {
		transport := tr.Clone()
		transport.ResponseHeaderTimeout = 30 * time.Second
		defer transport.CloseIdleConnections()
		client.Transport = transport
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, resp.Body)
	}
}

func parseContentRangeTotal(header string) int64 {
	idx := strings.LastIndex(header, "/")
	if idx < 0 {
		return 0
	}
	total, err := strconv.ParseInt(strings.TrimSpace(header[idx+1:]), 10, 64)
	if err != nil || total <= 0 {
		return 0
	}
	return total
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
