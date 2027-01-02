package emby

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

const ticksPerSecond = 10_000_000.0

// FetchEpisodeMarkers 只向服务端发送真实条目 ID，复合 ID 的后半段用于选择媒体版本。
func (c *Client) FetchEpisodeMarkers(ctx context.Context, src model.MediaSource, episodeID string) []model.EpisodeMarker {
	itemID, mediaID := parseEmbyItemAndSourceID(episodeID)
	if itemID == "" || c.ensureReady(ctx, &src) != nil {
		return nil
	}
	client := BuildHTTPClient(src)
	id := url.PathEscape(itemID)
	// 条目 ID 保持原始格式，所有备用接口也需传递版本参数，避免取到主剪辑的标记。
	query := url.Values{}
	if mediaID != itemID {
		query.Set("MediaSourceId", mediaID)
	}
	if src.Type == model.SourceEmby {
		// Emby 原生标记在视频详情的 Chapters 中；兼容只提供第三方标记的服务器。
		var info struct {
			ID                    string `json:"Id"`
			Chapters              []markerChapter
			AniKinoCreditEndTicks *int64
			MediaSources          []struct {
				ID                    string `json:"Id"`
				Chapters              []markerChapter
				AniKinoCreditEndTicks *int64
			}
		}
		fields := "Fields=Chapters,MediaSources"
		if len(query) > 0 {
			fields += "&" + query.Encode()
		}
		path := fmt.Sprintf("/Users/%s/Items/%s?%s", url.PathEscape(src.UserID), id, fields)
		if c.getJSON(ctx, client, src, path, &info) == nil && (info.ID == "" || info.ID == itemID) {
			primary := mediaID == itemID || mediaID == "mediasource_"+itemID
			// 主版本的详情可携带彩蛋边界；备用版本只读取精确匹配的媒体源。
			if primary {
				if markers := embyChapterMarkers(info.Chapters, info.AniKinoCreditEndTicks); len(markers) > 0 {
					return markers
				}
			}
			for i, ms := range info.MediaSources {
				if ms.ID == mediaID || (mediaID == itemID && i == 0) {
					end := ms.AniKinoCreditEndTicks
					if end == nil && primary {
						end = info.AniKinoCreditEndTicks
					}
					if markers := embyChapterMarkers(ms.Chapters, end); len(markers) > 0 {
						return markers
					}
					break
				}
			}
		}
	}
	suffix := ""
	if len(query) > 0 {
		suffix = "?" + query.Encode()
	}
	return c.fetchJellyfinMarkers(ctx, client, src, id, suffix)
}

type markerChapter struct {
	MarkerType         string
	StartPositionTicks *int64
}

// embyChapterMarkers 按时间配对片头起止点；普通章节和孤立的结束标记都不参与猜测。
func embyChapterMarkers(chapters []markerChapter, creditEndTicks *int64) []model.EpisodeMarker {
	var points []markerChapter
	for _, ch := range chapters {
		if ch.StartPositionTicks != nil && *ch.StartPositionTicks >= 0 {
			points = append(points, ch)
		}
	}
	sort.SliceStable(points, func(i, j int) bool { return *points[i].StartPositionTicks < *points[j].StartPositionTicks })
	var markers []model.EpisodeMarker
	start := -1.0
	for _, ch := range points {
		sec := float64(*ch.StartPositionTicks) / ticksPerSecond
		switch strings.ToLower(strings.TrimSpace(ch.MarkerType)) {
		case "introstart":
			start = sec
		case "introend":
			if start >= 0 && sec > start {
				markers = append(markers, model.EpisodeMarker{Origin: "emby", Type: "intro", StartSec: start, EndSec: sec})
			}
			start = -1
		case "creditsstart":
			// AniKino Server 的精确终点保留片尾彩蛋。明确返回的错误终点不能当成整集末尾。
			credits := model.EpisodeMarker{Origin: "emby", Type: "credits", StartSec: sec, ToEnd: creditEndTicks == nil}
			if creditEndTicks != nil {
				if *creditEndTicks <= *ch.StartPositionTicks {
					continue
				}
				credits.EndSec = float64(*creditEndTicks) / ticksPerSecond
			}
			markers = append(markers, credits)
		}
	}
	return markers
}

// skipperSegment 兼容 Intro Skipper 两代秒数格式，缺失起点不能当成从零开始。
type skipperSegment struct {
	Valid                *bool
	Start, End           *float64
	IntroStart, IntroEnd *float64
}

// marker 不跨格式拼接字段，并尊重旧版插件显式返回的无效标记。
func (s skipperSegment) marker(kind string) (model.EpisodeMarker, bool) {
	start, end := s.Start, s.End
	if start == nil && end == nil {
		start, end = s.IntroStart, s.IntroEnd
	}
	if (s.Valid != nil && !*s.Valid) || start == nil || end == nil || *start < 0 || *end <= *start {
		return model.EpisodeMarker{}, false
	}
	return model.EpisodeMarker{Type: kind, Origin: "intro-skipper", StartSec: *start, EndSec: *end}, true
}

// fetchJellyfinMarkers 优先使用 MediaSegments，插件仅补齐缺少的类型。
func (c *Client) fetchJellyfinMarkers(ctx context.Context, client *http.Client, src model.MediaSource, id, suffix string) []model.EpisodeMarker {
	var response struct {
		Items []struct {
			Type                 string
			StartTicks, EndTicks *int64
		}
	}
	var markers []model.EpisodeMarker
	var intro, credits bool
	if c.getJSON(ctx, client, src, "/MediaSegments/"+id+suffix, &response) == nil {
		for _, seg := range response.Items {
			if seg.StartTicks == nil || seg.EndTicks == nil || *seg.StartTicks < 0 || *seg.EndTicks <= *seg.StartTicks {
				continue
			}
			var kind string
			switch strings.ToLower(strings.TrimSpace(seg.Type)) {
			case "intro":
				kind, intro = "intro", true
			case "outro", "credits":
				kind, credits = "credits", true
			default:
				continue
			}
			markers = append(markers, model.EpisodeMarker{Type: kind, Origin: "jellyfin", StartSec: float64(*seg.StartTicks) / ticksPerSecond, EndSec: float64(*seg.EndTicks) / ticksPerSecond})
		}
	}
	if intro && credits || ctx.Err() != nil {
		return markers
	}

	// 10.11 不再提供旧的 IntroTimestamps，优先使用可同时返回片头和片尾的接口。
	var segments struct{ Introduction, Credits skipperSegment }
	base := "/Episode/" + id + "/"
	if c.getJSON(ctx, client, src, base+"IntroSkipperSegments"+suffix, &segments) == nil {
		if m, ok := segments.Introduction.marker("intro"); ok && !intro {
			markers = append(markers, m)
		}
		if m, ok := segments.Credits.marker("credits"); ok && !credits {
			markers = append(markers, m)
		}
	} else if !intro && ctx.Err() == nil {
		var legacy skipperSegment
		if c.getJSON(ctx, client, src, base+"IntroTimestamps"+suffix, &legacy) == nil {
			if m, ok := legacy.marker("intro"); ok {
				markers = append(markers, m)
			}
		}
	}
	return markers
}
