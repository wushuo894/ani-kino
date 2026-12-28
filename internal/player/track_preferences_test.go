package player

import (
	"slices"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// 片源顺序与语言偏好不同时，速览和起播使用同一套选轨优先级。
func TestPreviewPlaybackTracks(t *testing.T) {
	isDefault := true
	tracks := []model.MediaTrack{
		{Type: "audio", Language: "eng", IsDefault: &isDefault},
		{Type: "subtitle", Language: "jpn", IsDefault: &isDefault},
		{Type: "audio", Language: "ja"},
		{Type: "subtitle", Language: "chi", Title: "繁體中文"},
		{Type: "subtitle", Language: "chi", Title: "简体中文", External: true},
		{Type: "subtitle", Title: "Danmaku"},
	}
	cfg := model.AppSettings{PreferAudioLang: "jpn,en", PreferSubtitleLang: "chs,sc,zh-hans,zho,chi,zh"}
	preview := PreviewPlaybackTracks(tracks, cfg)
	if !slices.Equal(preview.AudioOrder, []int{2, 0}) || !slices.Equal(preview.SubtitleOrder, []int{4, 3, 1}) || !preview.SubtitleEnabled {
		t.Fatalf("首选语言排序错误：%+v", preview)
	}

	cfg.PreferAudioLang = ""
	cfg.PreferSubtitleLang = ""
	preview = PreviewPlaybackTracks(tracks, cfg)
	if !slices.Equal(preview.AudioOrder, []int{0, 2}) || !slices.Equal(preview.SubtitleOrder, []int{1, 3, 4}) || preview.SubtitleEnabled {
		t.Fatalf("默认音轨或字幕关闭状态错误：%+v", preview)
	}
}

// 手动选择使用实际轨道 ID，不能把详情页的顺序或字幕挂载顺序当成 ID。
func TestRequestedPlaybackTracks(t *testing.T) {
	firstIndex, secondIndex := 2, 5
	audio := []mpvTrackItem{
		{ID: 1, Type: "audio", Lang: "jpn", Index: &firstIndex},
		{ID: 3, Type: "audio", Lang: "jpn", Index: &secondIndex},
	}
	choice := model.PlaybackTrackChoice{Track: model.MediaTrack{Language: "ja", SourceIndex: &secondIndex}}
	if id := requestedTrackID(audio, "audio", &choice); id != 3 {
		t.Fatalf("手动音轨映射错误：%d", id)
	}

	subs := []model.SubtitleTrack{
		{Title: "简体中文", URL: "字幕 A", SourceIndex: &firstIndex},
		{Title: "简体中文", URL: "字幕 B", SourceIndex: &secondIndex},
	}
	selection := model.PlaybackTrackSelection{Subtitle: &model.PlaybackTrackChoice{
		Track: model.MediaTrack{Title: "简体中文", External: true, SourceIndex: &secondIndex},
	}}
	if resolved := requestedExternalSubtitle(subs, &selection); resolved != "字幕 B" {
		t.Fatalf("手动外挂字幕映射错误：%q", resolved)
	}
	selection.Subtitle.Track.SourceIndex = nil
	selection.Subtitle.Ordinal = 1
	if resolved := requestedExternalSubtitle(subs, &selection); resolved != "字幕 B" {
		t.Fatalf("同名外挂字幕未按原始轨道顺序区分：%q", resolved)
	}
}
