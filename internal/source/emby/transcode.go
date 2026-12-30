package emby

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// TranscodedPlayback 包含服务端为指定媒体版本建立的 HLS 会话。
type TranscodedPlayback struct {
	URL, SessionID string
	Headers        map[string]string
}

type transcodedReportKey struct{}

// WithTranscodedPlaybackReport 标明生命周期事件属于服务端转码会话。
func WithTranscodedPlaybackReport(ctx context.Context) context.Context {
	return context.WithValue(ctx, transcodedReportKey{}, true)
}

// playbackReportMethod 保留普通直放的默认上报方式。
func playbackReportMethod(ctx context.Context) string {
	if ctx.Value(transcodedReportKey{}) == true {
		return "Transcode"
	}
	return "DirectPlay"
}

// OpenTranscodedPlayback 协商限码率 H.264/AAC HLS，时间轴从零开始，由播放器定位原始进度。
func (c *Client) OpenTranscodedPlayback(ctx context.Context, src model.MediaSource, episodeID string, maxBitrate int64, audioIndex *int) (TranscodedPlayback, error) {
	// 转码协商与返回地址解析共用播放器回源策略。
	ctx = netproxy.PlaybackContext(ctx)
	if err := c.ensureReady(ctx, &src); err != nil {
		return TranscodedPlayback{}, err
	}
	itemID, mediaID := parseEmbyItemAndSourceID(episodeID)
	if itemID == "" || maxBitrate <= 0 {
		return TranscodedPlayback{}, errors.New("Emby 降码率缺少有效的媒体或码率")
	}
	body := map[string]any{
		"UserId": src.UserID, "MediaSourceId": mediaID, "StartTimeTicks": 0, "MaxStreamingBitrate": maxBitrate,
		"IsPlayback": true, "EnableDirectPlay": false, "EnableDirectStream": false, "EnableTranscoding": true,
		"AllowVideoStreamCopy": false, "AllowAudioStreamCopy": false, "SubtitleStreamIndex": -1, "MaxAudioChannels": 2,
		"DeviceProfile": map[string]any{
			"Name": "AniKino", "SupportedMediaTypes": "Video", "MaxStreamingBitrate": maxBitrate,
			"TranscodingProfiles": []map[string]any{{
				"Type": "Video", "Context": "Streaming", "Protocol": "hls", "Container": "ts",
				"VideoCodec": "h264", "AudioCodec": "aac", "MaxAudioChannels": "2",
			}},
		},
	}
	if audioIndex != nil && *audioIndex >= 0 {
		body["AudioStreamIndex"] = *audioIndex
	}
	var response struct {
		PlaySessionID string
		MediaSources  []struct {
			ID, TranscodingURL, TranscodingSubProtocol string
			RequiredHTTPHeaders                        map[string]string
		}
	}
	path := "/Items/" + url.PathEscape(itemID) + "/PlaybackInfo"
	if err := c.postJSONDecode(ctx, BuildHTTPClient(src), src, path, body, &response); err != nil {
		return TranscodedPlayback{}, err
	}
	base := src.URL
	if DynamicEndpointEnabled(src) {
		resolved, err := resolveDynamicEndpoint(ctx, src, nil)
		if err != nil {
			return TranscodedPlayback{}, err
		}
		base = resolved.base.String()
	}
	for _, media := range response.MediaSources {
		if media.ID != mediaID || media.TranscodingURL == "" {
			continue
		}
		target, err := embyTranscodeURL(base, media.TranscodingURL)
		if err != nil {
			return TranscodedPlayback{}, err
		}
		if !strings.EqualFold(media.TranscodingSubProtocol, "hls") && !strings.HasSuffix(strings.ToLower(target.Path), ".m3u8") {
			break
		}
		headers := make(http.Header)
		req := &http.Request{Header: headers}
		for key, value := range media.RequiredHTTPHeaders {
			headers.Set(key, value)
		}
		setRequestAuth(req, src.Type, effectiveToken(src))
		result := make(map[string]string, len(headers))
		for key, values := range headers {
			result[key] = values[0]
		}
		if response.PlaySessionID != "" {
			return TranscodedPlayback{URL: target.String(), SessionID: response.PlaySessionID, Headers: result}, nil
		}
	}
	return TranscodedPlayback{}, errors.New("Emby 未返回当前媒体版本的 HLS 转码会话")
}

// embyTranscodeURL 保留部署路径，并限制带登录信息的转码地址留在原服务端。
func embyTranscodeURL(server, raw string) (*url.URL, error) {
	base, err := url.Parse(normalizeBaseURL(server) + "/")
	if err != nil {
		return nil, err
	}
	ref, err := url.Parse(raw)
	if err != nil || ref.User != nil {
		return nil, errors.New("Emby 转码地址无效")
	}
	if ref.Host == "" && ref.Scheme == "" && strings.HasPrefix(ref.Path, "/") && !strings.HasPrefix(ref.Path, base.Path) {
		ref.Path = strings.TrimPrefix(ref.Path, "/")
		ref.RawPath = strings.TrimPrefix(ref.RawPath, "/")
	}
	target := base.ResolveReference(ref)
	if target.Scheme != base.Scheme || !strings.EqualFold(target.Host, base.Host) || target.User != nil {
		return nil, errors.New("Emby 转码地址与服务器不同源")
	}
	return target, nil
}
