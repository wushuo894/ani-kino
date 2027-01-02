package player

import (
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestChapterSkipBounds 覆盖录屏中的两次整集误跳，以及正常片头、片尾和彩蛋。
func TestChapterSkipBounds(t *testing.T) {
	for _, tc := range []struct {
		name, kind                           string
		duration, position, start, end, want float64
	}{
		{"开场广告误标片尾", "ed", 1261, 11, 11, 1261, 0},
		{"正片误标片尾", "ed", 1111, 141, 141, 1111, 0},
		{"错误章节持续到后段", "ed", 1111, 1080, 141, 1111, 0},
		{"未知时长", "ed", 0, 20, 10, 90, 0},
		{"片头缺失终点", "op", 1111, 10, 0, 0, 0},
		{"正常片头", "op", 1111, 12, 10, 100, 100},
		{"片尾后有彩蛋", "ed", 1111, 1001, 1000, 1090, 1090},
		{"正常末章", "ed", 1111, 1010, 1000, 1111, 1110.5},
	} {
		st := model.PlayerPlaybackState{DurationSec: tc.duration, PositionSec: tc.position}
		ok := offerChapterSkip(&st, tc.kind, tc.start, tc.end)
		if ok != (tc.want > 0) || st.SkipTargetSec != tc.want {
			t.Errorf("%s: ok=%v target=%v want=%v", tc.name, ok, st.SkipTargetSec, tc.want)
		}
	}
}

// TestChapterTitleMatch 只识别明确的章节名，避免包含 op、ed、ending 的普通标题误触发。
func TestChapterTitleMatch(t *testing.T) {
	for title, want := range map[string]string{
		"OP2": "op", "Opening - Theme": "op", "片头曲": "op", "【ED】": "ed", "ED 01": "ed", "片尾": "ed",
		"Open": "", "Edit": "", "Pending": "", "正文片尾预告": "", "IntroEnd": "", "Introduction to Go": "",
	} {
		if got := detectChapterSkipKind(title); got != want {
			t.Errorf("%q: got %q want %q", title, got, want)
		}
	}
}

// TestSkipMarkerPriority 同类型按整集判断优先级，章节开关只控制文件内置的片段。
func TestSkipMarkerPriority(t *testing.T) {
	remote := model.EpisodeMarker{Type: "intro", Origin: "jellyfin", StartSec: 110, EndSec: 180}
	invalid := model.EpisodeMarker{Type: "intro", StartSec: 0, EndSec: 1200}
	credits := model.EpisodeMarker{Type: "credits", Origin: "emby", StartSec: 1100, ToEnd: true}
	for _, tc := range []struct {
		name     string
		position float64
		enabled  bool
		marker   model.EpisodeMarker
		origin   string
		target   float64
	}{
		{"未进入服务器片头时屏蔽本地片头", 5, true, remote, "", 0},
		{"章节关闭后仍可使用服务器", 120, false, remote, "jellyfin", 180},
		{"服务器没有提供片尾", 1120, true, remote, "chapter", 1199.5},
		{"章节关闭后禁用兜底", 1120, false, remote, "", 0},
		{"无效服务器标记不占用片头", 5, true, invalid, "chapter", 90},
		{"原生片尾按实际时长跳转", 1110, true, credits, "emby", 1199.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := Manager{activeLoadGen: 7, currentMarkers: []model.EpisodeMarker{tc.marker}}
			m.activeReq.Settings.SkipIntroEnabled = tc.enabled
			st := model.PlayerPlaybackState{PlaybackReady: true, DurationSec: 1200, PositionSec: tc.position,
				Chapters: []model.PlayerChapter{{Title: "OP", Time: 0}, {Title: "正片", Time: 90}, {Title: "ED", Time: 1100}}}
			m.applySkipMarkersLocked(&st)
			if st.SkipOrigin != tc.origin || st.SkipTargetSec != tc.target || (tc.target > 0 && st.SkipLoadGen != 7) {
				t.Errorf("origin=%s target=%v gen=%v", st.SkipOrigin, st.SkipTargetSec, st.SkipLoadGen)
			}
		})
	}
}
