package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/subtitle"
)

const firstOverlayCaptionID = 1 << 20

// nativeCaptionSession 保存同一个 AVPlayer 实例的外挂轨。状态由 Manager.mu 保护，
// commit 则串行化选轨提交，包括短暂释放 Manager.mu 调用 AppKit 的阶段。
type nativeCaptionSession struct {
	ctx                       context.Context
	cancel                    context.CancelFunc
	watchCancel               context.CancelFunc
	commit                    sync.Mutex
	sources                   []model.SubtitleTrack
	request                   uint64
	revision                  uint64
	selected                  int
	cues                      []model.PlayerSubtitleCue
	assPath                   string
	fontDirs                  []string
	embeddedFrom, embeddedEnd int
	manualSelection           bool
	notice                    string
}

func (s *nativeCaptionSession) stopWatchLocked() {
	if s.watchCancel != nil {
		s.watchCancel()
		s.watchCancel = nil
	}
}

// avASSInput 将完整的 ASS/SSA 脚本和字体目录交给原生 libass 渲染器。
type avASSInput struct {
	script      []byte
	lib         string
	fonts       []string
	growingFile string
	sourceStart float64
}

// findSubtitleRenderer 优先复用播放器资源中的 libass，亦支持系统独立安装。
func (m *Manager) findSubtitleRenderer(mpvPath string) string {
	var dirs []string
	if mpv := m.discoverLibmpv(mpvPath); mpv != "" {
		dirs = append(dirs, filepath.Dir(mpv))
	}
	dirs = append(dirs, "/opt/homebrew/opt/libass/lib", "/usr/local/opt/libass/lib", "/opt/local/lib")
	for _, dir := range dirs {
		for _, name := range []string{"libass.dylib", "libass.9.dylib"} {
			file := filepath.Join(dir, name)
			if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
				return file
			}
		}
	}
	return ""
}

// nativeSubtitleFormat 优先使用片源元数据，原始地址或代理地址的扩展名作为后备。
func nativeSubtitleFormat(sub model.SubtitleTrack) string {
	format := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(sub.Format), "."))
	if format == "" {
		format = strings.ToLower(strings.TrimPrefix(TargetFormatHint(subtitleSource(sub), sub.Title), "."))
	}
	return format
}

// isNativeTextSubtitle 判断外挂字幕能否由现有文本字幕层渲染。
func isNativeTextSubtitle(sub model.SubtitleTrack) bool {
	format := nativeSubtitleFormat(sub)
	switch format {
	case "srt", "subrip", "vtt", "webvtt":
		return true
	default:
		return subtitle.IsTTMLFormat(format)
	}
}

// isASSSubtitle 判断外挂字幕能否保留脚本并用 libass 渲染。
func isASSSubtitle(sub model.SubtitleTrack) bool {
	format := nativeSubtitleFormat(sub)
	return format == "ass" || format == "ssa"
}

// nativeCaptionError 在选轨时区分字幕格式不兼容与运行组件缺失。
func nativeCaptionError(sub model.SubtitleTrack, assReady, ffmpegReady bool) error {
	switch {
	case isNativeTextSubtitle(sub):
		return nil
	case isASSSubtitle(sub):
		if !assReady {
			return errors.New("此 ASS/SSA 字幕需要 libass，可在「内核与画质」安装")
		}
	case isBitmapSubtitle(nativeSubtitleFormat(sub)):
		if !ffmpegReady {
			return errors.New("此图形字幕需要 FFmpeg，可在「内核与画质」安装")
		}
	default:
		return errors.New("此字幕格式需要 libmpv")
	}
	return nil
}

// init 保存按片源顺序排列的字幕列表，跳过没有地址的条目。
func (s *nativeCaptionSession) init(subs, extracted []model.SubtitleTrack, assPath string, fontDirs []string) {
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.assPath, s.fontDirs = assPath, fontDirs
	for _, sub := range subs {
		if subtitleSource(sub) != "" && s.sourceID(sub) == 0 {
			s.sources = append(s.sources, sub)
		}
	}
	s.embeddedFrom = len(s.sources)
	s.sources = append(s.sources, extracted...)
	s.embeddedEnd = len(s.sources)
}

// isExtracted 判断该字幕是否从 MKV 内封轨提取，选轨记忆仍按原始媒体轨保存。
func (s *nativeCaptionSession) isExtracted(id int) bool {
	index := id - firstOverlayCaptionID
	return index >= s.embeddedFrom && index < s.embeddedEnd
}

// sourceID 使用与 libmpv 相同的路径归一化规则避免同一外挂重复出现。
func (s *nativeCaptionSession) sourceID(sub model.SubtitleTrack) int {
	key := normalizeSubSourceKey(subtitleSource(sub))
	for i, existing := range s.sources {
		if key == normalizeSubSourceKey(subtitleSource(existing)) {
			return firstOverlayCaptionID + i
		}
	}
	return 0
}

// currentSource 为现有外挂字幕转换和翻译入口返回当前字幕地址。
func (s *nativeCaptionSession) currentSource() string {
	if s.selected >= firstOverlayCaptionID {
		return subtitleSource(s.sources[s.selected-firstOverlayCaptionID])
	}
	return ""
}

// handoffSelection 将增量缓存中的内封字幕转换回原始流索引，外挂字幕沿用原地址。
func (s *nativeCaptionSession) handoffSelection() (string, *model.PlaybackTrackChoice) {
	if s.selected < firstOverlayCaptionID {
		return "", nil
	}
	index := s.selected - firstOverlayCaptionID
	sub := s.sources[index]
	if !s.isExtracted(s.selected) {
		return subtitleSource(sub), nil
	}
	return "", &model.PlaybackTrackChoice{
		Track:   model.MediaTrack{Type: "subtitle", Title: sub.Title, Language: sub.Language, Codec: sub.Format, SourceIndex: sub.SourceIndex},
		Ordinal: index - s.embeddedFrom,
	}
}

// playbackTracks 合并原生字幕与外挂文本字幕，确保同一时间只有一条主字幕处于选中态。
func (s *nativeCaptionSession) playbackTracks(embedded []model.PlayerTrack) []model.PlayerTrack {
	result := make([]model.PlayerTrack, 0, len(embedded)+len(s.sources))
	for _, track := range embedded {
		track.Selected = track.Selected && s.selected == 0
		result = append(result, track)
	}
	for i, sub := range s.sources {
		id := firstOverlayCaptionID + i
		title := strings.TrimSpace(sub.Title)
		if title == "" {
			title = strings.TrimSpace(sub.Language)
		}
		result = append(result, model.PlayerTrack{
			ID: id, Type: "sub", Title: title, Lang: sub.Language, Codec: nativeSubtitleFormat(sub),
			Selected: id == s.selected, External: !s.isExtracted(id),
		})
	}
	return result
}

// NativeSubtitleCues 返回指定版本当前选中的字幕内容，防止切集后交付旧字幕。
func (m *Manager) NativeSubtitleCues(revision uint64) []model.PlayerSubtitleCue {
	m.mu.Lock()
	defer m.mu.Unlock()
	if native := m.activeNative; native != nil && revision != 0 && native.captions.revision == revision {
		return native.captions.cues
	}
	return []model.PlayerSubtitleCue{}
}

// autoSelectNativeCaption 还原片源字幕记忆，或自动加载最匹配首选语言的外挂字幕。
func (m *Manager) autoSelectNativeCaption(active *nativePlayback, req PlayRequest) {
	selection := req.TrackSelection
	if selection != nil && selection.SubtitlesOff {
		return
	}
	m.mu.Lock()
	captions := &active.captions
	sources := append([]model.SubtitleTrack(nil), captions.sources...)
	embeddedFrom, embeddedEnd := captions.embeddedFrom, captions.embeddedEnd
	m.mu.Unlock()
	if selection != nil && selection.Subtitle != nil && !selection.Subtitle.Track.External {
		tracks := make([]mpvTrackItem, 0, embeddedEnd-embeddedFrom)
		for i := embeddedFrom; i < embeddedEnd; i++ {
			sub := sources[i]
			tracks = append(tracks, mpvTrackItem{
				ID: firstOverlayCaptionID + i, Type: "sub", Title: sub.Title, Lang: sub.Language, Index: sub.SourceIndex,
			})
		}
		if id := requestedTrackID(tracks, "sub", selection.Subtitle); id > 0 {
			m.restoreNativeCaption(active, id)
		} else if active.files.video != "" && selection.Subtitle.Track.Codec != "" {
			// 转封装可能跳过缺少组件的内封轨，仍需解释记忆轨为何未恢复。
			sub := model.SubtitleTrack{Format: selection.Subtitle.Track.Codec}
			if err := nativeCaptionError(sub, canRenderASS(captions.assPath), findMKVTool("ffmpeg") != ""); err != nil {
				m.noteNativeCaptionFailure(active, err)
			}
		}
		return
	}
	wanted := req.startSubtitle
	if wanted == "" {
		wanted = requestedExternalSubtitle(req.Subtitles, selection)
	}
	// 先恢复手动选轨；全局关闭时，找不到该轨就保持关闭。
	if wanted != "" {
		for i, sub := range sources {
			if subtitleSource(sub) == wanted {
				m.restoreNativeCaption(active, firstOverlayCaptionID+i)
				return
			}
		}
	}
	if req.Settings.PreferSubtitleLang == "" {
		return
	}
	assReady, ffmpegReady := canRenderASS(captions.assPath), findMKVTool("ffmpeg") != ""
	id, score := 0, -1
	for i, sub := range sources {
		source := subtitleSource(sub)
		if source == "" || nativeCaptionError(sub, assReady, ffmpegReady) != nil {
			continue
		}
		rank := scoreSubtitleTrack(
			mpvTrackItem{Title: sub.Title, Lang: sub.Language, External: i < embeddedFrom || i >= embeddedEnd}, req.Settings.PreferSubtitleLang,
		)
		if rank > score {
			id = firstOverlayCaptionID + i
			score = rank
		}
	}
	if id > 0 {
		_, _ = m.selectNativeCaption(active, id, true)
	}
}

// restoreNativeCaption 提示记忆轨恢复失败，视频保持播放。
func (m *Manager) restoreNativeCaption(active *nativePlayback, id int) {
	if _, err := m.selectNativeCaption(active, id, true); err != nil && !errors.Is(err, context.Canceled) {
		m.noteNativeCaptionFailure(active, err)
	}
}

// noteNativeCaptionFailure 防止过期的自动恢复提示盖过已经生效的手动选择。
func (m *Manager) noteNativeCaptionFailure(active *nativePlayback, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeNative == active && !active.captions.manualSelection {
		active.captions.notice = "未能恢复上次选择的字幕：" + err.Error()
	}
}

// selectNativeCaption 切换原生字幕、关闭字幕或选择播放列表内的外挂字幕。
func (m *Manager) selectNativeCaption(active *nativePlayback, id int, automatic bool) (*model.PlaybackTrackChoice, error) {
	return m.applyNativeCaption(active, id, nil, automatic)
}

// loadNativeExternalCaption 挂载手动选择或在线下载的外挂字幕。
func (m *Manager) loadNativeExternalCaption(active *nativePlayback, source string) error {
	source = resolveVobSubIndex(source)
	title := path.Base(source)
	if parsed, err := url.Parse(source); err == nil && parsed.Scheme != "" {
		title = path.Base(parsed.Path)
	}
	sub := model.SubtitleTrack{URL: source, Title: title}
	_, err := m.applyNativeCaption(active, 0, &sub, false)
	return err
}

// applyNativeCaption 在后台读取外挂，只有仍属于当前播放和当前选择的任务才能提交。
func (m *Manager) applyNativeCaption(active *nativePlayback, id int, newSource *model.SubtitleTrack, automatic bool) (*model.PlaybackTrackChoice, error) {
	captions := &active.captions
	captions.commit.Lock()
	m.mu.Lock()
	if m.activeNative != active || m.stoppedManually || (automatic && captions.request != 0) {
		m.mu.Unlock()
		captions.commit.Unlock()
		return nil, context.Canceled
	}
	captions.request++
	request := captions.request
	extracted := captions.isExtracted(id)
	sub := model.SubtitleTrack{}
	if newSource != nil {
		sub = *newSource
		id = captions.sourceID(sub)
	}
	if id >= firstOverlayCaptionID {
		index := id - firstOverlayCaptionID
		if index >= len(captions.sources) {
			m.mu.Unlock()
			captions.commit.Unlock()
			return nil, errors.New("字幕轨已失效")
		}
		sub = captions.sources[index]
	}
	m.mu.Unlock()
	captions.commit.Unlock()

	var cues []model.PlayerSubtitleCue
	var effect *avASSInput
	var bitmap *bitmapSubtitle
	growingText := false
	source := subtitleSource(sub)
	if source != "" {
		assReady := !isASSSubtitle(sub) || canRenderASS(captions.assPath)
		ffmpegReady := !isBitmapSubtitle(nativeSubtitleFormat(sub)) || findMKVTool("ffmpeg") != ""
		if err := nativeCaptionError(sub, assReady, ffmpegReady); err != nil {
			return nil, err
		}
		if isBitmapSubtitle(nativeSubtitleFormat(sub)) {
			var err error
			if extracted && active.files.live != nil {
				bitmap, err = openGrowingBitmapSubtitle(captions.ctx, sub, m.cacheDir, active.files.live.done, active.files.live.sourceStart)
			} else {
				bitmap, err = prepareBitmapSubtitle(captions.ctx, sub, m.cacheDir)
			}
			if err != nil {
				return nil, err
			}
		} else if extracted && active.files.live != nil && isASSSubtitle(sub) {
			effect = &avASSInput{
				growingFile: source, lib: captions.assPath, fonts: captions.fontDirs,
				sourceStart: active.files.live.sourceStart,
			}
		} else if extracted && active.files.live != nil && isNativeTextSubtitle(sub) {
			growingText = true
			cues = parseGrowingTextCaptionFile(source, active.files.live.sourceStart)
		} else {
			raw, err := readNativeCaption(captions.ctx, source)
			if err != nil {
				return nil, err
			}
			if isASSSubtitle(sub) {
				effect = &avASSInput{script: raw, lib: captions.assPath, fonts: captions.fontDirs}
			} else {
				if subtitle.IsTTMLFormat(nativeSubtitleFormat(sub)) {
					cues, err = subtitle.ParseTTMLCues(raw)
				} else {
					cues, err = subtitle.ParseTextCues(raw)
				}
				if err != nil {
					return nil, err
				}
			}
		}
	}
	defer func() {
		bitmap.close()
	}()
	captions.commit.Lock()
	defer captions.commit.Unlock()
	m.mu.Lock()
	current := m.activeNative == active && !m.stoppedManually && captions.request == request
	m.mu.Unlock()
	if !current {
		return nil, context.Canceled
	}
	nativeID := id
	if source != "" {
		nativeID = 0
	}
	if err := active.driver.selectSubtitle(nativeID, effect, bitmap); err != nil {
		return nil, err
	}
	bitmap = nil // 渲染器接管 PNG 缓存及其生命周期。

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeNative != active || m.stoppedManually {
		return nil, context.Canceled
	}
	captions.stopWatchLocked()
	captions.selected, captions.revision, captions.cues = 0, 0, nil
	captions.manualSelection = !automatic
	captions.notice = ""
	if source != "" {
		if id == 0 {
			id = firstOverlayCaptionID + len(captions.sources)
			captions.sources = append(captions.sources, sub)
		}
		captions.selected = id
		if len(cues) != 0 || growingText {
			m.subtitleRevision++
			if cues == nil {
				cues = []model.PlayerSubtitleCue{}
			}
			captions.revision, captions.cues = m.subtitleRevision, cues
		}
		if growingText && active.files.live != nil {
			watchCtx, watchCancel := context.WithCancel(captions.ctx)
			captions.watchCancel = watchCancel
			go m.watchGrowingTextCaption(watchCtx, active, request, source, active.files.live.sourceStart, active.files.live.done)
		}
	}
	var choice *model.PlaybackTrackChoice
	if captions.isExtracted(id) {
		choice = &model.PlaybackTrackChoice{
			Track: model.MediaTrack{
				Type: "subtitle", Title: sub.Title, Language: sub.Language, Codec: sub.Format, SourceIndex: sub.SourceIndex,
			},
			Ordinal: id - firstOverlayCaptionID - captions.embeddedFrom,
		}
	} else {
		choice = rememberNativeCaption(active.state.tracks, m.activeReq.Subtitles, sub, id)
	}
	// 记住明确关闭和原生轨选择，供同一集重新封装时恢复。
	if !automatic {
		selection := model.PlaybackTrackSelection{EpisodeID: m.activeReq.EpisodeID}
		if old := m.activeReq.TrackSelection; old != nil {
			selection = *old
		}
		selection.Subtitle, selection.SubtitlesOff = choice, id == 0
		m.activeReq.TrackSelection = &selection
	}
	return choice, nil
}

// rememberNativeCaption 复用跨内核字幕轨匹配规则，临时挂载的地址不进入设置。
func rememberNativeCaption(embedded []model.PlayerTrack, original []model.SubtitleTrack, sub model.SubtitleTrack, id int) *model.PlaybackTrackChoice {
	if id >= firstOverlayCaptionID {
		return rememberTrackChoice([]mpvTrackItem{
			{ID: id, Type: "sub", External: true, Path: subtitleSource(sub)},
		}, original, "sub", id)
	}
	tracks := make([]mpvTrackItem, 0, len(embedded))
	for _, track := range embedded {
		tracks = append(tracks, mpvTrackItem{ID: track.ID, Type: track.Type, Title: track.Title, Lang: track.Lang})
	}
	return rememberTrackChoice(tracks, original, "sub", id)
}

// readNativeCaption 按统一网络配置读取文本字幕，同时限制本地和远程输入大小。
func readNativeCaption(ctx context.Context, source string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	parsed, err := url.Parse(source)
	var reader io.ReadCloser
	if err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
		if err != nil {
			return nil, errors.New("无效的字幕地址")
		}
		req.Header.Set("User-Agent", model.UserAgent())
		resp, err := netproxy.SharedHTTPClient(false, 0).Do(req)
		if err != nil {
			return nil, errors.New("下载外挂字幕失败")
		}
		reader = resp.Body
		if resp.StatusCode != http.StatusOK {
			_ = reader.Close()
			return nil, fmt.Errorf("下载外挂字幕失败（HTTP %d）", resp.StatusCode)
		}
	} else {
		if parsed != nil && parsed.Scheme == "file" && (parsed.Host == "" || parsed.Host == "localhost") {
			source = parsed.Path
		}
		info, err := os.Stat(source)
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("无法读取外挂字幕文件")
		}
		reader, err = os.Open(source)
		if err != nil {
			return nil, errors.New("无法打开外挂字幕文件")
		}
	}
	defer reader.Close()
	const maxBytes = 10 << 20
	raw, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil || len(raw) > maxBytes {
		return nil, errors.New("读取外挂字幕失败或字幕文件过大")
	}
	if decoded, decErr := subtitle.DecodeSubtitleBytes(raw); decErr == nil {
		return decoded, nil
	}
	return raw, nil
}

// parseGrowingTextCaptionFile 解析后台持续追加的增量 WebVTT/SRT 文本字幕，并对齐片源起始时间。
func parseGrowingTextCaptionFile(filePath string, sourceStart float64) []model.PlayerSubtitleCue {
	raw, err := os.ReadFile(filePath)
	if err != nil || len(raw) == 0 {
		return nil
	}
	cues, err := subtitle.ParseTextCues(raw)
	if err != nil || len(cues) == 0 {
		return nil
	}
	if sourceStart > 0 {
		for i := range cues {
			cues[i].StartSec = max(0, cues[i].StartSec-sourceStart)
			cues[i].EndSec = max(cues[i].StartSec, cues[i].EndSec-sourceStart)
		}
	}
	return cues
}

// watchGrowingTextCaption 监听 FFmpeg 流式写入的增量文本字幕文件，有新台词落盘时自动刷新前端字幕列表。
func (m *Manager) watchGrowingTextCaption(ctx context.Context, active *nativePlayback, request uint64, filePath string, sourceStart float64, liveDone <-chan struct{}) {
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	var lastSize int64 = -1
	if info, err := os.Stat(filePath); err == nil {
		lastSize = info.Size()
	}
	refresh := func(force bool) {
		info, err := os.Stat(filePath)
		if err != nil {
			return
		}
		if !force && info.Size() == lastSize {
			return
		}
		lastSize = info.Size()
		parsed := parseGrowingTextCaptionFile(filePath, sourceStart)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.activeNative != active || m.stoppedManually || active.captions.request != request {
			return
		}
		if len(parsed) == len(active.captions.cues) && !force {
			return
		}
		if parsed == nil {
			parsed = []model.PlayerSubtitleCue{}
		}
		m.subtitleRevision++
		active.captions.revision = m.subtitleRevision
		active.captions.cues = parsed
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-liveDone:
			refresh(true)
			return
		case <-ticker.C:
			refresh(false)
		}
	}
}
