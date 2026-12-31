package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/store"
)

const playbackReportTimeout = 4 * time.Second

type playbackReport struct {
	pending store.PendingPlayback
	event   string
	paused  bool
	stop    bool
	intent  bool
}

// playbackProgress 持有单集播放的采样和上报队列。正在发送的请求结束后，只发送最新待发快照。
type playbackProgress struct {
	mediaSourceID string
	app           *App
	src           model.MediaSource
	reporter      source.PlaybackReporter
	history       model.WatchHistoryItem
	key           string
	id            string
	transcoded    bool
	ctx           context.Context

	mu       sync.Mutex
	started  bool
	closed   bool
	paused   bool
	hadSeek  bool
	lastSave time.Time
	lastPos  float64
	base     *model.PlaybackBookmark
	next     *playbackReport
	wake     chan struct{}
	done     chan struct{}
}

// playbackReporter 独立检查写入能力，历史读取与手工标记已看走各自的接口。
func (a *App) playbackReporter(src model.MediaSource) source.PlaybackReporter {
	if src.ID == "" || a.registry == nil {
		return nil
	}
	reporter, ok := a.registry.AsReporter(src.Type)
	if !ok {
		return nil
	}
	if capability, ok := reporter.(interface{ CanReportPlaybackProgress() bool }); ok && !capability.CanReportPlaybackProgress() {
		return nil
	}
	return reporter
}

// playbackEpisodeKey 让同一服务端单集的多个媒体版本共用一条待发进度。
func playbackEpisodeKey(kind, episodeID string) string {
	if isRemoteHistorySource(kind) {
		episodeID, _, _ = strings.Cut(episodeID, "::")
	}
	return episodeID
}

// playbackAccount 区分同一播放源改用新账号的情况，队列中只保存摘要。
func playbackAccount(src model.MediaSource) string {
	server := src.URL
	if len(src.Lines) != 0 {
		// 线路切换和排序共用播放记录，替换服务器地址后不补传旧队列。
		var lines []string
		for _, line := range src.Lines {
			lines = append(lines, line.URL)
		}
		sort.Strings(lines)
		server = strings.Join(lines, "\n")
	}
	credential := src.Token
	if credential == "" {
		credential = src.APIKey
	}
	if credential == "" {
		credential = src.Password
	}
	identity := strings.Join([]string{src.Type, server, src.UserID, src.Username, credential}, "\x00")
	return fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
}

// newPlaybackProgress 绑定一次播放的原始条目和播放源。
func (a *App) newPlaybackProgress(src model.MediaSource, reporter source.PlaybackReporter, history model.WatchHistoryItem) *playbackProgress {
	return &playbackProgress{
		app: a, src: src, reporter: reporter, history: history,
		key: playbackEpisodeKey(src.Type, history.EpisodeID), id: "anikino-" + newID(),
		wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
}

// sample 处理播放器采样，暂停、恢复和 seek 立即保存，连续播放按固定间隔保存。
func (p *playbackProgress) sample(sample player.PlaybackSample) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if !p.started {
		p.started = true
		p.paused = sample.Paused
		if p.reporter != nil {
			p.app.startPlaybackReport(p, sample)
		}
	}
	event := "timeupdate"
	if p.paused != sample.Paused {
		event = "unpause"
		if sample.Paused {
			event = "pause"
		}
	}
	p.paused = sample.Paused
	p.hadSeek = p.hadSeek || sample.Seeked
	interval := 10 * time.Second
	if p.reporter != nil {
		interval = 15 * time.Second
	}
	if event == "timeupdate" && !sample.Seeked {
		if sample.PositionSec < 5 || (!p.lastSave.IsZero() &&
			(time.Since(p.lastSave) < interval || (p.reporter == nil && sample.PositionSec == p.lastPos))) {
			return
		}
	}
	p.lastSave, p.lastPos = time.Now(), sample.PositionSec
	p.saveLocked(sample.PositionSec, sample.DurationSec, false, false, false, sample.Seeked || event != "timeupdate", event)
}

// finish 先持久化停止位置，再把最后一次上报交给后台发送。
func (p *playbackProgress) finish(pos, dur float64, naturalEnd, failed bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.closed = true
	completed := p.started && pos > 0 && !failed && (naturalEnd || (dur > 0 && pos/dur >= 0.85))
	if p.started {
		p.saveLocked(pos, dur, completed, failed, true, false, "stopped")
		if p.reporter == nil {
			p.app.scheduleAutoWebDAVPushForSource(p.history.SourceID, "playback-ended")
		}
	}
	return completed
}

// saveLocked 在会话锁内保存采样，确保迟到的播放中事件不会覆盖停止位置。
func (p *playbackProgress) saveLocked(pos, dur float64, completed, failed, stop, intent bool, event string) {
	history := p.history
	history.PositionSec, history.DurationSec, history.Completed = pos, dur, completed
	history.UpdatedAt = time.Now().UnixMilli()
	checkpoint := pos > 0 || p.hadSeek || !p.lastSave.IsZero()
	if p.reporter == nil {
		if checkpoint {
			if err := p.app.store.UpsertWatchHistory(history); err != nil {
				log.Printf("[AniKino][Playback] 保存本机进度失败：%s", netproxy.DiagnosticError(err))
			}
		}
		return
	}
	pending := store.PendingPlayback{
		History: history, EpisodeKey: p.key, Account: playbackAccount(p.src), MediaSourceID: p.mediaSourceID,
		SessionID: p.id, Transcoded: p.transcoded, Base: p.base, Failed: failed,
	}
	if checkpoint {
		pending.Revision = newID()
		if err := p.app.store.SavePendingPlayback(context.Background(), pending); err != nil {
			log.Printf("[AniKino][Playback] 保存待上传进度失败：%s", netproxy.DiagnosticError(err))
		}
	}
	p.next = &playbackReport{pending: pending, event: event, paused: p.paused, stop: stop, intent: intent}
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// run 串行发送开播、进度与停止；切集时先等旧会话完成发送。
func (p *playbackProgress) run(previous *playbackProgress, start player.PlaybackSample) {
	defer close(p.done)
	if previous != nil {
		select {
		case <-previous.done:
		case <-p.ctx.Done():
			return
		}
	}
	p.refreshBase(nil)
	// 开播、首次暂停和后续进度都要绑定当前分卷的同一媒体源。
	initial := playbackReport{pending: store.PendingPlayback{
		MediaSourceID: p.mediaSourceID,
		History:       model.WatchHistoryItem{EpisodeID: p.history.EpisodeID, PositionSec: start.PositionSec, DurationSec: start.DurationSec},
		SessionID:     p.id, Transcoded: p.transcoded,
	}, event: "start", paused: start.Paused}
	opened := p.send(initial)
	if opened && isRemoteHistorySource(p.src.Type) {
		p.refreshBase(&initial.pending.History)
	}
	if start.Paused && opened {
		initial.event = "pause"
		p.send(initial)
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	var failed *playbackReport
	conflicted := false
	_, hasHistory := p.app.registry.AsHistory(p.src.Type)
	canRead := hasHistory || isRemoteHistorySource(p.src.Type)
	for {
		var retry bool
		select {
		case <-p.ctx.Done():
			return
		case <-p.wake:
		case <-ticker.C:
			retry = true
		}
		p.mu.Lock()
		report := p.next
		p.next = nil
		if report != nil && report.pending.Revision != "" && failed == nil {
			report.pending.Base = p.base
		}
		p.mu.Unlock()
		retrying := report == nil && retry
		if retrying && canRead {
			report = failed
		}
		if report == nil {
			continue
		}
		if report.intent && !retrying {
			failed, conflicted = nil, false
		}
		if capability, ok := p.reporter.(interface{ CanReportPlaybackState() bool }); ok &&
			!report.stop && !capability.CanReportPlaybackState() {
			continue
		}
		if failed != nil && canRead && !conflicted {
			if report.pending.Base == nil {
				report.pending.Base = failed.pending.Base
			}
			current, err := p.readBookmark()
			switch {
			case err != nil:
				p.persistBase(report.pending)
				if report.stop {
					return
				}
				failed = report
				continue
			case playbackAlreadySaved(report.pending.History, current) &&
				!report.paused && report.event == "timeupdate":
				// 用服务器已确认的位置推进基准，结束事件仍需单独提交。
				if !report.stop {
					report.pending.Base = &current
					p.persistBase(report.pending)
					p.app.confirmPlaybackProgress(report.pending, false, false)
					failed = nil
					p.setBase(current)
					continue
				}
			case !samePlaybackBookmark(report.pending.Base, current):
				conflicted = report.pending.Base != nil
				if !conflicted {
					// 没有比对依据时继续保留本机续播点。
					if report.stop {
						return
					}
					failed = report
					continue
				}
			}
		}
		if conflicted {
			p.app.confirmPlaybackProgress(report.pending, report.stop, true)
			if report.stop {
				return
			}
			continue
		}
		if report.pending.Revision != "" {
			p.persistBase(report.pending)
		}
		if !opened && !report.stop {
			initial.pending.History = report.pending.History
			opened = p.send(initial)
		}
		sent := p.send(*report)
		if sent {
			failed = nil
			if report.pending.Revision != "" {
				p.app.confirmPlaybackProgress(report.pending, report.stop, false)
			}
		} else if report.pending.Revision != "" {
			failed = report
		}
		if sent && report.pending.Revision != "" {
			if bookmark, ok := p.refreshBase(&report.pending.History); ok {
				report.pending.Base = &bookmark
				p.persistBase(report.pending)
			}
		}
		if report.stop {
			return
		}
	}
}

// persistBase 将发送前使用的服务端比对依据写入队列。
func (p *playbackProgress) persistBase(pending store.PendingPlayback) {
	if pending.Revision != "" {
		if err := p.app.store.UpdatePendingPlaybackBase(p.ctx, pending); err != nil && p.ctx.Err() == nil {
			log.Printf("[AniKino][Playback] 更新待上传进度失败：%s", netproxy.DiagnosticError(err))
		}
	}
}

// readBookmark 为轻量的单集进度读取保留独立超时。
func (p *playbackProgress) readBookmark() (model.PlaybackBookmark, error) {
	ctx, cancel := context.WithTimeout(p.ctx, 2*time.Second)
	defer cancel()
	return p.app.readPlaybackBookmark(ctx, p.src, p.history.ItemID, p.history.EpisodeID)
}

// setBase 为后续采样共享已观察到的服务端状态。
func (p *playbackProgress) setBase(bookmark model.PlaybackBookmark) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.base = &bookmark
}

// refreshBase 在进度已送达后读取服务端状态，为断网后的冲突判断保存可靠基准。
func (p *playbackProgress) refreshBase(sent *model.WatchHistoryItem) (model.PlaybackBookmark, bool) {
	bookmark, err := p.readBookmark()
	if err != nil {
		return bookmark, false
	}
	// 延迟返回的其他设备状态不能被当成本机最后一次成功写入的位置。
	if sent != nil && !(sent.Completed && bookmark.Played) && math.Abs(sent.PositionSec-bookmark.PositionSec) >= 1.01 {
		return bookmark, false
	}
	p.setBase(bookmark)
	return bookmark, true
}

// send 在有限时间内发送一个状态，失败时保留持久化记录。
func (p *playbackProgress) send(report playbackReport) bool {
	p.app.playbackSendMu.Lock()
	defer p.app.playbackSendMu.Unlock()
	ctx, cancel := context.WithTimeout(p.ctx, playbackReportTimeout)
	defer cancel()
	if err := p.app.sendPlaybackReport(ctx, p.src, p.reporter, report); err != nil {
		log.Printf("[AniKino][Playback] 上报失败 source=%q state=%s error=%s", p.src.ID, report.event, netproxy.DiagnosticError(err))
		return false
	}
	return true
}

// startPlaybackReport 按启动顺序连接各集的发送任务，并为退出提供统一的取消信号。
func (a *App) startPlaybackReport(p *playbackProgress, start player.PlaybackSample) {
	a.playbackProgressMu.Lock()
	defer a.playbackProgressMu.Unlock()
	if a.playbackClosing {
		return
	}
	if a.playbackReportCtx == nil {
		a.playbackReportCtx, a.playbackReportStop = context.WithCancel(context.Background())
	}
	p.ctx = a.playbackReportCtx
	previous := a.playbackProgress
	a.playbackProgress = p
	a.playbackWorkers.Add(1)
	go func() {
		defer a.playbackWorkers.Done()
		p.run(previous, start)
	}()
}

// stopPlaybackReports 取消未发送完的请求并等发送协程退出，未确认数据保留在队列。
func (a *App) stopPlaybackReports() {
	a.playbackProgressMu.Lock()
	a.playbackClosing = true
	if a.playbackReportStop != nil {
		a.playbackReportStop()
	}
	a.playbackProgressMu.Unlock()
	done := make(chan struct{})
	go func() {
		a.playbackWorkers.Wait()
		close(done)
	}()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// waitForPlaybackProgress 给最终上报短暂的提交窗口，超时后由持久化队列继续处理。
func (a *App) waitForPlaybackProgress() {
	a.playbackProgressMu.Lock()
	current := a.playbackProgress
	a.playbackProgressMu.Unlock()
	if current == nil {
		return
	}
	timer := time.NewTimer(1500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-current.done:
	case <-timer.C:
	}
}
