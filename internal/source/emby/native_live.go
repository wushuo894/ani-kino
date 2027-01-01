package emby

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// ListenNative 复用已验证的连接线路、代理和证书设置。断线后重连并通知调用方补一次全源快照。
func (c *Client) ListenNative(ctx context.Context, src model.MediaSource, changed func(kind, library string)) {
	backoff := time.Second
	for ctx.Err() == nil && c.Native(ctx, src).Features["LibraryEvents"] {
		start := time.Now()
		c.listenNativeOnce(ctx, src, changed)
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			backoff = min(time.Minute, 2*backoff)
		}
	}
}

// listenNativeOnce 令牌只随握手请求头发送，WebSocket 中的媒体数据不直接写入界面或缓存。
func (c *Client) listenNativeOnce(ctx context.Context, src model.MediaSource, changed func(kind, library string)) {
	req, err := newAPIRequest(ctx, http.MethodGet, src, "/websocket", nil)
	if err != nil {
		return
	}
	if DynamicEndpointEnabled(src) {
		endpoint, err := resolveDynamicEndpoint(ctx, src, nil)
		if err != nil {
			return
		}
		entry, err := url.Parse(normalizeBaseURL(src.URL))
		if err != nil {
			return
		}
		next, ok := rebaseDynamicURL(req.URL, entry, endpoint.base)
		if !ok {
			return
		}
		req.URL = next
	}
	switch req.URL.Scheme {
	case "https":
		req.URL.Scheme = "wss"
	case "http":
		req.URL.Scheme = "ws"
	default:
		return
	}
	tr := netproxy.SharedTransport(src.SkipTLSVerifyForActiveLine())
	dialer := websocket.Dialer{Proxy: tr.Proxy, NetDialContext: tr.DialContext, TLSClientConfig: tr.TLSClientConfig, HandshakeTimeout: 8 * time.Second}
	conn, resp, err := dialer.DialContext(ctx, req.URL.String(), req.Header)
	if err != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	conn.SetReadLimit(1 << 20)
	// 服务端每 30 秒发送一次 Ping，丢失两个心跳后主动重连。
	ping := conn.PingHandler()
	conn.SetPingHandler(func(data string) error {
		_ = conn.SetReadDeadline(time.Now().Add(80 * time.Second))
		return ping(data)
	})
	changed("Connected", "")
	for {
		_ = conn.SetReadDeadline(time.Now().Add(80 * time.Second))
		var msg struct {
			MessageType string
			Data        json.RawMessage
		}
		if conn.ReadJSON(&msg) != nil {
			return
		}
		var data struct{ LibraryID, UserID string }
		switch msg.MessageType {
		case "LibraryChanged":
			if json.Unmarshal(msg.Data, &data) == nil {
				changed(msg.MessageType, data.LibraryID)
			}
		case "UserDataChanged", "WatchHistoryChanged":
			if json.Unmarshal(msg.Data, &data) == nil && data.UserID == src.UserID {
				changed(msg.MessageType, "")
			}
		}
	}
}
