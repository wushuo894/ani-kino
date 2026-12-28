package player

import (
	"cmp"
	"slices"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
	"golang.org/x/text/language"
)

// PreviewPlaybackTracks 按起播规则给详情页轨道排序，索引指向片源返回的原始轨道列表。
func PreviewPlaybackTracks(tracks []model.MediaTrack, settings model.AppSettings) model.PlaybackTrackPreview {
	preview := model.PlaybackTrackPreview{
		AudioOrder:      []int{},
		SubtitleOrder:   []int{},
		SubtitleEnabled: settings.PreferSubtitleLang != "",
	}
	var audio, subs []mpvTrackItem
	for index, track := range tracks {
		candidate := mpvTrackItem{
			ID: index + 1, Lang: track.Language, Title: track.Title, External: track.External,
			Default: track.IsDefault != nil && *track.IsDefault,
		}
		switch track.Type {
		case "audio":
			audio = append(audio, candidate)
		case "subtitle":
			// 用片源的默认/强制标记预估 mpv 在首选语言未命中时的原生选择。
			if strings.EqualFold(strings.TrimSpace(track.Title), "Danmaku") {
				continue
			}
			candidate.Type = "sub"
			candidate.Selected = candidate.Default || (track.IsForced != nil && *track.IsForced)
			subs = append(subs, candidate)
		}
	}
	rankAudioTracks(audio, settings.PreferAudioLang)
	if preview.SubtitleEnabled {
		prefer := settings.PreferSubtitleLang
		chosen, _ := pickBestSubtitleID(subs, prefer)
		slices.SortStableFunc(subs, func(a, b mpvTrackItem) int {
			switch {
			case a.ID == b.ID:
				return 0
			case a.ID == chosen:
				return -1
			case b.ID == chosen:
				return 1
			default:
				return cmp.Compare(scoreSubtitleTrack(b, prefer), scoreSubtitleTrack(a, prefer))
			}
		})
	}
	for _, track := range audio {
		preview.AudioOrder = append(preview.AudioOrder, track.ID-1)
	}
	for _, track := range subs {
		preview.SubtitleOrder = append(preview.SubtitleOrder, track.ID-1)
	}
	return preview
}

// rankAudioTracks 先匹配语言，再优先同语言的默认轨道，最后保留原始轨道顺序。
func rankAudioTracks(tracks []mpvTrackItem, prefer string) {
	prefs := splitLangTokens(prefer)
	slices.SortStableFunc(tracks, func(a, b mpvTrackItem) int {
		if order := cmp.Compare(audioLanguageScore(b.Lang, prefs), audioLanguageScore(a.Lang, prefs)); order != 0 {
			return order
		}
		switch {
		case a.Default == b.Default:
			return 0
		case a.Default:
			return -1
		default:
			return 1
		}
	})
}

// audioLanguageScore 兼容二、三字母语言代码，并优先匹配首选语言的完整标签。
func audioLanguageScore(raw string, prefs []string) int {
	tag, err := language.Parse(strings.ReplaceAll(strings.TrimSpace(raw), "_", "-"))
	if err != nil {
		return 0
	}
	base, _ := tag.Base()
	if base.ISO3() == "und" {
		return 0
	}
	for index, pref := range prefs {
		wanted, err := language.Parse(strings.ReplaceAll(pref, "_", "-"))
		if err != nil {
			continue
		}
		wantedBase, _ := wanted.Base()
		if base == wantedBase {
			score := (len(prefs) - index) * 2
			if tag == wanted {
				score++
			}
			return score
		}
	}
	return 0
}

// requestedTrackID 用片源流索引匹配实际轨道，缺少索引时用标题、语言和同类顺序匹配。
func requestedTrackID(tracks []mpvTrackItem, kind string, choice *model.PlaybackTrackChoice) int {
	if choice == nil {
		return 0
	}
	target := choice.Track
	bestID, bestScore, ordinal := 0, 0, 0
	for _, track := range tracks {
		if track.Type != kind || track.External != target.External ||
			(kind == "sub" && strings.EqualFold(strings.TrimSpace(track.Title), "Danmaku")) {
			continue
		}
		position := ordinal
		ordinal++
		targetLang, actualLang := strings.TrimSpace(target.Language), strings.TrimSpace(track.Lang)
		langMatch := targetLang != "" && (strings.EqualFold(targetLang, actualLang) ||
			audioLanguageScore(actualLang, []string{strings.ToLower(targetLang)}) > 0)
		if targetLang != "" && actualLang != "" && targetLang != "und" && actualLang != "und" && !langMatch {
			continue
		}
		if target.SourceIndex != nil && track.Index != nil && *target.SourceIndex == *track.Index {
			return track.ID
		}
		score := 0
		if title := strings.TrimSpace(target.Title); title != "" && strings.EqualFold(title, strings.TrimSpace(track.Title)) {
			score += 4
		}
		if langMatch {
			score += 2
		}
		if position == choice.Ordinal && (score > 0 || target.SourceIndex == nil || track.Index == nil) {
			score++
		}
		if score > bestScore {
			bestID, bestScore = track.ID, score
		}
	}
	return bestID
}

// rememberTrackChoice 用实际轨道生成持久化标识，外挂字幕只记录片源元数据，不落盘播放地址。
func rememberTrackChoice(tracks []mpvTrackItem, subtitles []model.SubtitleTrack, kind string, id int) *model.PlaybackTrackChoice {
	ordinal := 0
	for _, track := range tracks {
		if track.Type != kind || (kind == "sub" && strings.EqualFold(strings.TrimSpace(track.Title), "Danmaku")) {
			continue
		}
		if !track.External && track.ID != id {
			ordinal++
		}
		if track.ID != id {
			continue
		}
		if kind == "sub" && track.External {
			key := normalizeSubSourceKey(track.Path)
			for index, sub := range subtitles {
				if key != "" && key == normalizeSubSourceKey(subtitleSource(sub)) {
					return &model.PlaybackTrackChoice{
						Track: model.MediaTrack{
							Type: "subtitle", Title: sub.Title, Language: sub.Language, Codec: sub.Format,
							External: true, SourceIndex: sub.SourceIndex,
						},
						Ordinal: index,
					}
				}
			}
			return nil
		}
		trackType := kind
		if kind == "sub" {
			trackType = "subtitle"
		}
		return &model.PlaybackTrackChoice{
			Track: model.MediaTrack{
				Type: trackType, Title: track.Title, Language: track.Lang, Codec: track.Codec,
				External: track.External, SourceIndex: track.Index,
			},
			Ordinal: ordinal,
		}
	}
	return nil
}

// subtitleSource 与挂载字幕时使用同一个已解析的本地路径或远端地址。
func subtitleSource(sub model.SubtitleTrack) string {
	if path := strings.TrimSpace(sub.FilePath); path != "" {
		return path
	}
	return strings.TrimSpace(sub.URL)
}

// requestedExternalSubtitle 在按语言重排外挂字幕之前定位手动选中的字幕。
func requestedExternalSubtitle(subs []model.SubtitleTrack, selection *model.PlaybackTrackSelection) string {
	if selection == nil || selection.Subtitle == nil || !selection.Subtitle.Track.External || selection.SubtitlesOff {
		return ""
	}
	tracks := make([]mpvTrackItem, 0, len(subs))
	for index, sub := range subs {
		if subtitleSource(sub) != "" {
			tracks = append(tracks, mpvTrackItem{
				ID: index + 1, Type: "sub", Title: sub.Title, Lang: sub.Language, External: true, Index: sub.SourceIndex,
			})
		}
	}
	if id := requestedTrackID(tracks, "sub", selection.Subtitle); id > 0 {
		return subtitleSource(subs[id-1])
	}
	return ""
}
