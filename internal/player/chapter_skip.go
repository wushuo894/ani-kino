package player

import (
	"context"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// loadMarkersLocked 不阻塞首帧。复用内核切集、切源或重播时，旧请求不能覆盖新一轮结果。
func (m *Manager) loadMarkersLocked(req PlayRequest) {
	if m.cancelMarkers != nil {
		m.cancelMarkers()
		m.cancelMarkers = nil
	}
	m.currentMarkers = append([]model.EpisodeMarker(nil), req.Markers...)
	if len(m.currentMarkers) > 0 || req.FetchMarkers == nil {
		return
	}
	gen := m.activeLoadGen
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	m.cancelMarkers = cancel
	go func() {
		defer cancel()
		markers := req.FetchMarkers(ctx)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.activeLoadGen != gen || m.cancelMarkers == nil {
			return
		}
		m.cancelMarkers = nil
		if m.playing && !m.stoppedManually && m.session == req.Session {
			m.currentMarkers = markers
		}
	}()
}

// 标题必须以明确的片段名开始。允许 OP2、ED 01、片头曲及分隔符后的曲名，
// 不把 Open、Edit、Introduction to ... 或正文中的子串当作章节标记。
var chapterTitle = regexp.MustCompile(`(?i)^(op|ed|opening|ending|intro|outro|片头曲?|片尾曲?)([[:space:]]*[0-9]{1,2})?([[:space:]]*[-_:：、.～—–/|][[:space:]]*.+)?$`)

// detectChapterSkipKind 只识别内置章节的标题，服务端使用结构化类型。
func detectChapterSkipKind(title string) string {
	match := chapterTitle.FindStringSubmatch(strings.Trim(strings.TrimSpace(title), "[]【】()（） "))
	if match == nil {
		return ""
	}
	switch strings.ToLower(match[1]) {
	case "op", "opening", "intro", "片头", "片头曲":
		return "op"
	default:
		return "ed"
	}
}

// skipTarget 独立于当前播放位置校验完整区间，错误标记不能抢占本地同类型章节。
func skipTarget(duration float64, kind string, start, end float64) (float64, bool) {
	if !(duration > 0 && start >= 0 && end <= duration+1) {
		return 0, false
	}
	end = math.Min(end, duration)
	if end-start <= 0.5 || end-start > math.Min(300, duration*0.35) {
		return 0, false
	}
	switch kind {
	case "op":
		return end, start < duration/2 && end < duration-0.5
	case "ed":
		// 末章留半秒正常播完，按章节原始起点判断，避免错误长章节在后半段生效。
		return math.Min(end, duration-0.5), start >= duration*0.6
	default:
		return 0, false
	}
}

// offerChapterSkip 只在实际处于标记范围内时向前端提供跳转。
func offerChapterSkip(st *model.PlayerPlaybackState, kind string, start, end float64) bool {
	target, valid := skipTarget(st.DurationSec, kind, start, end)
	if !valid || st.PositionSec < start || st.PositionSec >= target-0.5 {
		return false
	}
	st.SkipKind, st.SkipStartSec, st.SkipTargetSec = kind, start, target
	if kind == "op" {
		st.SkipLabel = "跳过片头"
	} else {
		st.SkipLabel = "跳过片尾"
	}
	return true
}

// applySkipMarkersLocked 双内核共用优先级。等待服务端返回时禁止章节抢先触发；
// 片头和片尾分别判断，服务端仅提供片头时仍可使用文件片尾。
func (m *Manager) applySkipMarkersLocked(st *model.PlayerPlaybackState) {
	if !st.PlaybackReady || m.cancelMarkers != nil || m.stoppedManually || m.transitioning {
		return
	}
	var hasIntro, hasCredits bool
	for _, marker := range m.currentMarkers {
		var kind string
		switch marker.Type {
		case "intro":
			kind = "op"
		case "credits":
			kind = "ed"
			if marker.ToEnd {
				marker.EndSec = st.DurationSec
			}
		default:
			continue
		}
		if _, ok := skipTarget(st.DurationSec, kind, marker.StartSec, marker.EndSec); !ok {
			continue
		}
		hasIntro = hasIntro || kind == "op"
		hasCredits = hasCredits || kind == "ed"
		if offerChapterSkip(st, kind, marker.StartSec, marker.EndSec) {
			st.SkipLoadGen = m.activeLoadGen
			st.SkipOrigin = marker.Origin
			if st.SkipOrigin == "" {
				st.SkipOrigin = "server"
			}
			return
		}
	}
	if !m.activeReq.Settings.SkipIntroEnabled || (hasIntro && hasCredits) {
		return
	}
	// 以同一份进度快照定位章节，避免另查 chapter 时跳转已改变当前章节。
	for i := len(st.Chapters) - 1; i >= 0; i-- {
		ch := st.Chapters[i]
		if ch.Time > st.PositionSec {
			continue
		}
		kind := detectChapterSkipKind(ch.Title)
		if kind == "" || (kind == "op" && hasIntro) || (kind == "ed" && hasCredits) {
			return
		}
		end := st.DurationSec
		if i+1 < len(st.Chapters) {
			end = st.Chapters[i+1].Time
		}
		if offerChapterSkip(st, kind, ch.Time, end) {
			st.SkipLoadGen = m.activeLoadGen
			st.SkipOrigin = "chapter"
		}
		return
	}
}
