package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

// SelectRememberedTrack 切换当前轨道并返回可跨播放会话恢复的轨道标识。
func (m *Manager) SelectRememberedTrack(kind string, id int) (version model.PlaybackTrackVersion, choice *model.PlaybackTrackChoice, err error) {
	m.mu.Lock()
	native, req := m.activeNative, m.activeReq
	m.mu.Unlock()
	if native != nil {
		if kind == "audio" {
			if len(native.mkvAudioTracks) > 0 {
				choice, err = m.switchNativeMKVAudio(native, id)
				return req.TrackVersion, choice, err
			}
			choice, err = native.driver.selectAudio(id)
			return req.TrackVersion, choice, err
		}
		if kind != "subtitle" {
			return version, nil, errors.New("不支持的轨道类型")
		}
		choice, err = m.selectNativeCaption(native, id, false)
		return req.TrackVersion, choice, err
	}
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()

	m.mu.Lock()
	api, ctx, gen := m.api, m.activeCtx, m.activeLoadGen
	req = m.activeReq
	m.mu.Unlock()
	if api == nil || ctx == 0 {
		return version, nil, errors.New("当前没有活动中的播放器")
	}
	property, trackType, value := "aid", "audio", strconv.Itoa(id)
	if kind == "subtitle" {
		property, trackType = "sid", "sub"
		if id <= 0 {
			value = "no"
		}
	}
	if code := api.setPropertyString(ctx, property, value); code < 0 {
		return version, nil, fmt.Errorf("切换轨道失败（错误码 %d）", code)
	}
	if id > 0 {
		choice = rememberTrackChoice(readPlaybackTracks(api, ctx), req.Subtitles, trackType, id)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeCtx != ctx || m.activeLoadGen != gen {
		return version, nil, context.Canceled
	}
	if kind == "subtitle" {
		m.userPickedSub.Store(true)
	}
	return req.TrackVersion, choice, nil
}

// LoadExternalSubtitle 播放中临时挂载本地外挂字幕文件并立即选中为主字幕（若已加载同路径则直接切换不重复添加）。
func (m *Manager) LoadExternalSubtitle(subPath string) error {
	subPath = resolveVobSubIndex(strings.TrimSpace(subPath))
	if subPath == "" {
		return errors.New("字幕路径为空")
	}
	m.mu.Lock()
	native := m.activeNative
	generation := m.activeLoadGen
	m.mu.Unlock()
	if native != nil {
		return m.loadNativeExternalCaption(native, subPath)
	}
	subPath, err := m.prepareMPVSubtitle(model.SubtitleTrack{URL: subPath})
	if err != nil {
		return err
	}
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()

	m.mu.Lock()
	api := m.api
	ctx := m.activeCtx
	active := m.playing && api != nil && ctx != 0 && m.activeLoadGen == generation
	m.mu.Unlock()
	if !active {
		return errors.New("当前未在播放")
	}

	if existingID := findExternalSubtitleTrackID(api, ctx, subPath); existingID > 0 {
		if code := api.setPropertyString(ctx, "sid", strconv.Itoa(existingID)); code < 0 {
			return fmt.Errorf("切换字幕轨失败（错误码 %d）", code)
		}
		m.userPickedSub.Store(true)
		return nil
	}
	if code := api.commandString(ctx, fmt.Sprintf("sub-add %s select", quoteMPV(subPath))); code < 0 {
		return fmt.Errorf("加载外挂字幕失败（错误码 %d）", code)
	}
	m.userPickedSub.Store(true)
	return nil
}

func normalizeSubSourceKey(src string) string {
	s := strings.TrimSpace(src)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return s
	}
	cleaned := filepath.Clean(s)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

func existingExternalSubtitleKeys(api *libmpvAPI, ctx uintptr) map[string]struct{} {
	keys := make(map[string]struct{})
	raw := readStringProp(api, ctx, "track-list")
	if raw == "" {
		return keys
	}
	var tracks []struct {
		Type        string `json:"type"`
		External    bool   `json:"external"`
		ExternalSrc string `json:"external-filename"`
	}
	if json.Unmarshal([]byte(raw), &tracks) != nil {
		return keys
	}
	for _, t := range tracks {
		if t.Type == "sub" && t.External {
			if k := normalizeSubSourceKey(t.ExternalSrc); k != "" {
				keys[k] = struct{}{}
			}
		}
	}
	return keys
}

func findExternalSubtitleTrackID(api *libmpvAPI, ctx uintptr, targetSrc string) int {
	targetKey := normalizeSubSourceKey(targetSrc)
	if targetKey == "" {
		return 0
	}
	raw := readStringProp(api, ctx, "track-list")
	if raw == "" {
		return 0
	}
	var tracks []struct {
		ID          int    `json:"id"`
		Type        string `json:"type"`
		External    bool   `json:"external"`
		ExternalSrc string `json:"external-filename"`
	}
	if json.Unmarshal([]byte(raw), &tracks) != nil {
		return 0
	}
	for _, t := range tracks {
		if t.Type == "sub" && t.External && normalizeSubSourceKey(t.ExternalSrc) == targetKey {
			return t.ID
		}
	}
	return 0
}

func quoteMPV(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

// mpvTrackItem 对应播放器解封装后读取的轨道信息。
type mpvTrackItem struct {
	ID       int    `json:"id"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Lang     string `json:"lang"`
	Selected bool   `json:"selected"`
	External bool   `json:"external"`
	Default  bool   `json:"default"`
	Index    *int   `json:"ff-index"`
	Codec    string `json:"codec"`
	Path     string `json:"external-filename"`
}

// applyInitialTrackSelection 映射详情页选择到本次解封装的实际轨道 ID。
func (m *Manager) applyInitialTrackSelection(api *libmpvAPI, ctx uintptr, req PlayRequest) {
	var audioSelected bool
	if choice := req.TrackSelection; choice != nil {
		tracks := readPlaybackTracks(api, ctx)
		if id := requestedTrackID(tracks, "audio", choice.Audio); id > 0 {
			audioSelected = api.setPropertyString(ctx, "aid", strconv.Itoa(id)) >= 0
		}
		if choice.Subtitle != nil && !choice.Subtitle.Track.External && !choice.SubtitlesOff {
			if id := requestedTrackID(tracks, "sub", choice.Subtitle); id > 0 && api.setPropertyString(ctx, "sid", strconv.Itoa(id)) >= 0 {
				m.userPickedSub.Store(true)
			}
		}
	}
	if !audioSelected {
		ensurePreferredAudioSelected(api, ctx, req.Settings.PreferAudioLang)
	}
}

// readPlaybackTracks 读取 mpv 识别到的实际轨道。
func readPlaybackTracks(api *libmpvAPI, ctx uintptr) []mpvTrackItem {
	raw := readStringProp(api, ctx, "track-list")
	var tracks []mpvTrackItem
	if raw == "" || json.Unmarshal([]byte(raw), &tracks) != nil {
		return nil
	}
	return tracks
}

// ensurePreferredAudioSelected 只在确实匹配首选语言时显式选轨，其余情况沿用 mpv 原生选择。
func ensurePreferredAudioSelected(api *libmpvAPI, ctx uintptr, preferLang string) {
	prefs := splitLangTokens(preferLang)
	if len(prefs) == 0 {
		return
	}
	var audio []mpvTrackItem
	for _, track := range readPlaybackTracks(api, ctx) {
		if track.Type == "audio" {
			audio = append(audio, track)
		}
	}
	rankAudioTracks(audio, preferLang)
	if len(audio) > 0 && !audio[0].Selected && audioLanguageScore(audio[0].Lang, prefs) > 0 {
		_ = api.setPropertyString(ctx, "aid", strconv.Itoa(audio[0].ID))
	}
}

// ensureSubtitleSelected 用播放时可读到的轨道更新主字幕，跳过弹幕轨。
func ensureSubtitleSelected(api *libmpvAPI, ctx uintptr, preferLang string) {
	tracks := readPlaybackTracks(api, ctx)
	chosenID, currentID := pickBestSubtitleID(tracks, preferLang)
	if chosenID > 0 && chosenID != currentID {
		log.Printf("[AniKino][Player] 自动切换主字幕：sid %d -> %d（prefer=%q）", currentID, chosenID, preferLang)
		_ = api.setPropertyString(ctx, "sid", strconv.Itoa(chosenID))
	}
}

// pickBestSubtitleID 在外挂字幕挂载完成后对全部非弹幕字幕轨打分，避免内封默认日语字幕压过外挂简体字幕。
func pickBestSubtitleID(tracks []mpvTrackItem, preferLang string) (chosenID int, currentSelectedID int) {
	var subs []mpvTrackItem
	for _, t := range tracks {
		if t.Type != "sub" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(t.Title), "Danmaku") {
			continue
		}
		if t.Selected && currentSelectedID == 0 {
			currentSelectedID = t.ID
		}
		subs = append(subs, t)
	}
	if len(subs) == 0 {
		return 0, currentSelectedID
	}

	bestID := 0
	bestScore := 0
	for _, t := range subs {
		sc := scoreSubtitleTrack(t, preferLang)
		if sc > bestScore {
			bestScore = sc
			bestID = t.ID
		}
	}
	if bestID > 0 {
		return bestID, currentSelectedID
	}
	// 所有字幕均未命中首选语言时：保留当前已选；若未选则优先外挂第一条，其次内封第一条
	if currentSelectedID > 0 {
		return currentSelectedID, currentSelectedID
	}
	for _, t := range subs {
		if t.External {
			return t.ID, currentSelectedID
		}
	}
	return subs[0].ID, currentSelectedID
}

func scoreSubtitleTrack(t mpvTrackItem, preferLang string) int {
	lang := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(t.Lang)), "_", "-")
	title := strings.ToLower(strings.TrimSpace(t.Title))
	prefs := splitLangTokens(preferLang)
	if len(prefs) == 0 {
		return 0
	}

	wantsSC := false
	wantsTC := false
	for _, p := range prefs {
		switch p {
		case "chs", "sc", "zh-hans", "zh-cn", "hans", "gb":
			wantsSC = true
		case "cht", "tc", "zh-hant", "zh-tw", "zh-hk", "hant", "big5":
			wantsTC = true
		}
	}

	score := 0
	// 1. 按用户首选语言代码顺序打分（越靠前分越高）
	for idx, p := range prefs {
		weight := 1000 - idx*20
		if weight < 200 {
			weight = 200
		}
		if lang != "" && (lang == p || strings.HasPrefix(lang, p+"-")) {
			if weight > score {
				score = weight
			}
			continue
		}
		if matchSubtitleToken(title, p) {
			if weight-10 > score {
				score = weight - 10
			}
		}
	}

	// 2. 中文/简繁/日/英语义别名兜底（兼容国内番剧常见的「简日/简体/繁日/中文/CHS/CHT/JPSC/SCJP/cmn」命名）
	prefAll := strings.ToLower(preferLang)
	wantsZH := wantsSC || wantsTC || strings.Contains(prefAll, "zho") || strings.Contains(prefAll, "chi") || strings.Contains(prefAll, "zh")
	if wantsZH {
		isSC := containsAny(title, "简", "chs", "hans", "gb", "jpsc", "scjp") ||
			matchSubtitleToken(title, "sc") ||
			lang == "chs" || lang == "zh-hans" || lang == "zh-cn" || lang == "cmn-hans"
		isTC := containsAny(title, "繁", "cht", "hant", "big5", "jptc", "tcjp") ||
			matchSubtitleToken(title, "tc") ||
			lang == "cht" || lang == "zh-hant" || lang == "zh-tw" || lang == "zh-hk" || lang == "cmn-hant"
		isZH := isSC || isTC ||
			containsAny(title, "中", "双语", "双字", "国语") ||
			lang == "zho" || lang == "chi" || lang == "zh" || lang == "cmn" ||
			strings.HasPrefix(lang, "zh-") || strings.HasPrefix(lang, "cmn-")

		if isZH && score == 0 {
			score = 600
		}
		if isZH {
			if wantsTC && !wantsSC {
				if isTC {
					score += 120
				} else if isSC {
					score += 40
				}
			} else {
				// 默认中文或简体偏好：简体明显优先于繁体与泛中文
				if isSC {
					score += 120
				} else if isTC {
					score += 40
				}
			}
		}
	} else if strings.Contains(prefAll, "jpn") || strings.Contains(prefAll, "ja") {
		if containsAny(title, "日", "jpn") || matchSubtitleToken(title, "ja") || matchSubtitleToken(title, "jp") || lang == "jpn" || lang == "ja" {
			if score == 0 {
				score = 600
			}
		}
	} else if strings.Contains(prefAll, "eng") || strings.Contains(prefAll, "en") {
		if containsAny(title, "英", "eng") || matchSubtitleToken(title, "en") || lang == "eng" || lang == "en" {
			if score == 0 {
				score = 600
			}
		}
	}

	// 3. 命中首选语言时，外挂字幕优先于同等级内封字幕
	if score > 0 && t.External {
		score += 35
	}
	return score
}

func splitLangTokens(raw string) []string {
	parts := strings.Split(strings.ToLower(raw), ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// matchSubtitleToken 对短英文语言代码（如 sc/tc/zh/ja/en）按非字母边界匹配，避免误伤普通英文单词。
func matchSubtitleToken(title, token string) bool {
	if title == "" || token == "" {
		return false
	}
	if len(token) >= 3 {
		return strings.Contains(title, token)
	}
	start := 0
	for {
		idx := strings.Index(title[start:], token)
		if idx < 0 {
			return false
		}
		abs := start + idx
		leftOK := abs == 0 || !isASCIILetter(title[abs-1])
		rightIdx := abs + len(token)
		rightOK := rightIdx == len(title) || !isASCIILetter(title[rightIdx])
		if leftOK && rightOK {
			return true
		}
		start = abs + len(token)
	}
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

