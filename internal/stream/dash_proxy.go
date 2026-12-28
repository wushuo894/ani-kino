package stream

import (
	"bytes"
	"crypto/hmac"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

const dashProxyPath = "/stream/proxy-range/dash/"
const dashContentType = "application/dash+xml"

var dashTemplate = regexp.MustCompile(`\$(?:RepresentationID|Number|Time|Bandwidth|SubNumber)(?:%\d*[diouxX])?\$`)
var dashEncodedTemplate = regexp.MustCompile(`\$(?:Number|Time|Bandwidth|SubNumber)%25\d*[diouxX]\$`)

// isDASHManifest 识别 MPD 响应，包括无 .mpd 扩展名但声明类型的地址。
func isDASHManifest(resp *http.Response) bool {
	ct, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	return strings.EqualFold(strings.TrimSpace(ct), dashContentType) || isDASHURL(resp.Request.URL)
}

// isDASHURL 判断地址是否已明确指向 MPD 播放清单。
func isDASHURL(u *url.URL) bool {
	return strings.EqualFold(path.Ext(u.Path), ".mpd")
}

// dashElement 保留原 XML 的节点、顺序及命名空间前缀。
type dashElement struct {
	start    xml.StartElement
	children []any // *dashElement 或非元素 XML token
}

// readDASHElement 读取一棵有界 XML 子树，保留播放器需要的附加属性及节点。
func readDASHElement(decoder *xml.Decoder, start xml.StartElement, depth int) (*dashElement, error) {
	if depth > 64 {
		return nil, errors.New("DASH XML nesting is too deep")
	}
	element := &dashElement{start: xml.CopyToken(start).(xml.StartElement)}
	for {
		token, err := decoder.RawToken()
		if err != nil {
			return nil, err
		}
		switch token := token.(type) {
		case xml.StartElement:
			child, err := readDASHElement(decoder, token, depth+1)
			if err != nil {
				return nil, err
			}
			element.children = append(element.children, child)
		case xml.EndElement:
			if token.Name != start.Name {
				return nil, errors.New("invalid DASH XML closing element")
			}
			return element, nil
		default:
			element.children = append(element.children, xml.CopyToken(token))
		}
	}
}

// dashXMLName 将 RawToken 中的前缀按原名称写回，沿用清单已有的 xmlns 声明。
func dashXMLName(name xml.Name) xml.Name {
	if name.Space != "" {
		return xml.Name{Local: name.Space + ":" + name.Local}
	}
	return name
}

// writeDASHElement 重新编码节点，让 XML 编码器处理地址里的 & 等转义。
func writeDASHElement(encoder *xml.Encoder, element *dashElement) error {
	start := element.start
	start.Name = dashXMLName(start.Name)
	for i := range start.Attr {
		start.Attr[i].Name = dashXMLName(start.Attr[i].Name)
	}
	if err := encoder.EncodeToken(start); err != nil {
		return err
	}
	for _, child := range element.children {
		if elem, ok := child.(*dashElement); ok {
			if err := writeDASHElement(encoder, elem); err != nil {
				return err
			}
		} else if err := encoder.EncodeToken(child.(xml.Token)); err != nil {
			return err
		}
	}
	return encoder.EncodeToken(start.End())
}

// dashText 返回 BaseURL 或 Location 节点中的 URL 文本。
func dashText(element *dashElement) string {
	var result strings.Builder
	for _, child := range element.children {
		if chars, ok := child.(xml.CharData); ok {
			result.Write(chars)
		}
	}
	return strings.TrimSpace(result.String())
}

// rewriteDASHManifest 给 MPD 建立本机 BaseURL，让 libmpv 继续展开分片模板和选择音视频轨。
func (sess *rangeProxySession) rewriteDASHManifest(resp *http.Response) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylistBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxPlaylistBytes {
		return nil, errors.New("DASH manifest is too large")
	}
	decoder := xml.NewDecoder(bytes.NewReader(body))
	for {
		token, err := decoder.RawToken()
		if err != nil {
			return nil, err
		}
		if root, ok := token.(xml.StartElement); ok {
			if root.Name.Local != "MPD" {
				return nil, errors.New("invalid DASH manifest")
			}
			element, err := readDASHElement(decoder, root, 0)
			if err != nil {
				return nil, err
			}
			sess.rewriteDASHElement(element, resp.Request.URL)
			var out bytes.Buffer
			out.WriteString(xml.Header)
			encoder := xml.NewEncoder(&out)
			if err := writeDASHElement(encoder, element); err != nil {
				return nil, err
			}
			if err := encoder.Flush(); err != nil {
				return nil, err
			}
			return out.Bytes(), nil
		}
	}
}

// rewriteDASHElement 保留 BaseURL 的继承与候选顺序，将需要改写的地址送到本地转发。
func (sess *rangeProxySession) rewriteDASHElement(element *dashElement, inherited *url.URL) {
	base := inherited
	hasBase := false
	for _, child := range element.children {
		entry, ok := child.(*dashElement)
		if !ok || entry.start.Name.Local != "BaseURL" {
			continue
		}
		ref := dashText(entry)
		original, err := inherited.Parse(ref)
		if err != nil || !isHTTPDASHOrigin(original) {
			continue
		}
		if !hasBase {
			base = original
			hasBase = true
		}
		// 只有最外层需要绝对基址，下层相对地址保留给播放器处理备选 CDN。
		if element.start.Name.Local == "MPD" || strings.HasPrefix(ref, "/") || original.Host != inherited.Host || original.Scheme != inherited.Scheme || strings.Contains(ref, "://") {
			entry.children = []any{xml.CharData(sess.dashProxyURL(original))}
		}
	}

	if element.start.Name.Local == "MPD" && !hasBase {
		// 插到 Period 等播放节点之前，同时保留 MPD 的 ProgramInformation 顺序。
		entry := &dashElement{
			start:    xml.StartElement{Name: xml.Name{Space: element.start.Name.Space, Local: "BaseURL"}},
			children: []any{xml.CharData(sess.dashProxyURL(inherited))},
		}
		index := 0
		for i, child := range element.children {
			child, ok := child.(*dashElement)
			if ok && child.start.Name.Local != "ProgramInformation" {
				break
			}
			index = i + 1
		}
		element.children = append(element.children, nil)
		copy(element.children[index+1:], element.children[index:])
		element.children[index] = entry
	}

	for i := range element.start.Attr {
		attr := &element.start.Attr[i]
		switch element.start.Name.Local {
		case "SegmentTemplate":
			switch attr.Name.Local {
			case "media", "initialization", "index", "bitstreamSwitching":
				attr.Value = sess.rewriteDASHReference(base, attr.Value, false)
			}
		case "SegmentURL":
			if attr.Name.Local == "media" || attr.Name.Local == "index" {
				attr.Value = sess.rewriteDASHReference(base, attr.Value, false)
			}
		case "Initialization", "RepresentationIndex", "BitstreamSwitching":
			if attr.Name.Local == "sourceURL" {
				attr.Value = sess.rewriteDASHReference(base, attr.Value, false)
			}
		}
	}

	for _, child := range element.children {
		entry, ok := child.(*dashElement)
		if !ok || entry.start.Name.Local == "BaseURL" {
			continue
		}
		if entry.start.Name.Local == "Location" {
			entry.children = []any{xml.CharData(sess.rewriteDASHReference(inherited, dashText(entry), true))}
			continue
		}
		sess.rewriteDASHElement(entry, base)
	}
}

// rewriteDASHReference 处理绝对及从域名根开始的引用，相对引用沿 BaseURL 继承。
func (sess *rangeProxySession) rewriteDASHReference(base *url.URL, raw string, force bool) string {
	ref := strings.TrimSpace(raw)
	if !force && !strings.HasPrefix(ref, "/") && !strings.Contains(ref, "://") {
		return raw
	}
	// DASH 格式化模板中的 %05d 不是 URL 转义，让 URL 解析通过后再恢复模板。
	escaped := dashTemplate.ReplaceAllStringFunc(ref, func(token string) string {
		return strings.ReplaceAll(token, "%", "%25")
	})
	target, err := base.Parse(escaped)
	if err != nil || !isHTTPDASHOrigin(target) {
		return raw
	}
	return dashEncodedTemplate.ReplaceAllStringFunc(sess.dashProxyURL(target), func(token string) string {
		return strings.Replace(token, "%25", "%", 1)
	})
}

// isHTTPDASHOrigin 限制回源方案，其他类型的清单引用保持原样。
func isHTTPDASHOrigin(target *url.URL) bool {
	return target.Host != "" && (target.Scheme == "http" || target.Scheme == "https")
}

// dashProxyURL 对上游 origin 签名，并保留原始路径、查询和相对 URL 解析语义。
func (sess *rangeProxySession) dashProxyURL(target *url.URL) string {
	origin := (&url.URL{Scheme: target.Scheme, Host: target.Host, User: target.User}).String()
	signed := base64.RawURLEncoding.EncodeToString([]byte(origin)) + "." +
		hex.EncodeToString(signProxyURL(sess.playlistSecret, "dash "+origin))
	resource := target.RequestURI()
	if target.Fragment != "" {
		resource += "#" + target.EscapedFragment()
	}
	return sess.localBaseURL + dashProxyPath + sess.id + "/" + signed + resource
}

// handleDASHProxy 转发播放器按 BaseURL 和模板生成的 HTTP 请求，保留 Range 及原始查询参数。
func (s *Server) handleDASHProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id, rest, ok := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), dashProxyPath), "/")
	signed, resource, hasResource := strings.Cut(rest, "/")
	if !ok || !hasResource {
		http.NotFound(w, r)
		return
	}
	sess := s.rangeProxySession(id)
	if sess == nil || sess.useDownloadUA {
		http.NotFound(w, r)
		return
	}
	encoded, sigHex, _ := strings.Cut(signed, ".")
	raw, decodeErr := base64.RawURLEncoding.DecodeString(encoded)
	sig, sigErr := hex.DecodeString(sigHex)
	if decodeErr != nil || sigErr != nil || !hmac.Equal(sig, signProxyURL(sess.playlistSecret, "dash "+string(raw))) {
		http.NotFound(w, r)
		return
	}
	target, err := url.Parse(string(raw))
	if err != nil || !isHTTPDASHOrigin(target) {
		http.NotFound(w, r)
		return
	}
	// 将解码的后缀设为路径，避免以 // 开头的片段覆盖已签名的域名。
	rawPath := "/" + resource
	target.Path, err = url.PathUnescape(rawPath)
	if err != nil {
		http.Error(w, "invalid DASH path", http.StatusBadRequest)
		return
	}
	target.RawPath = rawPath
	target.RawQuery = r.URL.RawQuery
	target.ForceQuery = r.URL.ForceQuery
	sess.passthrough(w, r, target.String())
}
