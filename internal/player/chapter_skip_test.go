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
