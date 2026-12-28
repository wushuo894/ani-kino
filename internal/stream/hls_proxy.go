package stream

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/wushuo894/ani-kino/internal/netproxy"
)

const maxPlaylistBytes = 2 << 20

var hlsURIAttribute = regexp.MustCompile(`\bURI="([^"]+)"`)

// isHLSPlaylist 同时识别带扩展名的直播地址与通过响应类型标识的播放列表。
func isHLSPlaylist(resp *http.Response) bool {
	return strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "mpegurl") ||
		strings.EqualFold(path.Ext(resp.Request.URL.Path), ".m3u8")
}

// rewriteHLSPlaylist 将相对和绝对的清单、分片与密钥地址都导回本地播放代理。
func (sess *rangeProxySession) rewriteHLSPlaylist(resp *http.Response) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylistBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxPlaylistBytes {
		return nil, fmt.Errorf("HLS 播放列表过大")
	}

	lines := strings.Split(string(body), "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			lines[i] = hlsURIAttribute.ReplaceAllStringFunc(line, func(attr string) string {
				ref := strings.TrimSuffix(strings.TrimPrefix(attr, `URI="`), `"`)
				return `URI="` + sess.hlsProxyURL(resp.Request.URL, ref) + `"`
			})
		} else if line != "" {
			lines[i] = sess.hlsProxyURL(resp.Request.URL, line)
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}

// hlsProxyURL 为清单引用签名，确保回环入口只能读取该会话发布的媒体地址。
func (sess *rangeProxySession) hlsProxyURL(base *url.URL, ref string) string {
	target, err := base.Parse(ref)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") {
		return ref
	}
	raw := target.String()
	q := url.Values{
		"id":  {sess.id},
		"url": {raw},
		"sig": {hex.EncodeToString(sess.signHLSURL(raw))},
	}
	// 保留文件名及扩展名，供播放器识别片段、子清单及加密密钥。
	return "/stream/proxy-range/" + proxyResourceName(target) + "?" + q.Encode()
}

// signHLSURL 用会话密钥鉴别本地入口收到的上游地址。
func (sess *rangeProxySession) signHLSURL(target string) []byte {
	return signProxyURL(sess.playlistSecret, target)
}

// signProxyURL 使用本地生成的密钥签发回源地址。
func signProxyURL(secret, target string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = io.WriteString(mac, target)
	return mac.Sum(nil)
}

// proxyResourceName 保留播放器识别格式所需的文件扩展名。
func proxyResourceName(u *url.URL) string {
	name := path.Base(u.Path)
	if name == "." || name == "/" {
		return "resource"
	}
	return url.PathEscape(name)
}

// ProxySubtitleURL 把 HTTP 外挂字幕接入共享代理，且不占用视频会话。
func (s *Server) ProxySubtitleURL(rawURL string, skipTLS bool) string {
	target, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") {
		return rawURL
	}
	if strings.HasPrefix(target.String(), s.baseURL+"/") {
		// 远程文件系统字幕通过现有文件入口回源，保留其缓存与鉴权。
		if target.Path == "/stream/file" {
			q := target.Query()
			q.Set("playback", "1")
			target.RawQuery = q.Encode()
		}
		return target.String()
	}
	tls := strconv.FormatBool(skipTLS)
	raw := target.String()
	q := url.Values{
		"url":     {raw},
		"skipTLS": {tls},
		"sig":     {hex.EncodeToString(signProxyURL(s.subtitleProxyKey, tls+" "+raw))},
	}
	return s.baseURL + "/stream/proxy-subtitle/" + proxyResourceName(target) + "?" + q.Encode()
}

// handleProxySubtitle 只转发应用签发的字幕请求并沿用来源的 TLS 策略。
func (s *Server) handleProxySubtitle(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	target, tls := query.Get("url"), query.Get("skipTLS")
	sig, err := hex.DecodeString(query.Get("sig"))
	if err != nil || !hmac.Equal(sig, signProxyURL(s.subtitleProxyKey, tls+" "+target)) {
		http.NotFound(w, r)
		return
	}
	sess := rangeProxySession{rawURL: target, client: netproxy.SharedHTTPClient(tls == "true", 0)}
	sess.passthrough(w, r, target)
}
