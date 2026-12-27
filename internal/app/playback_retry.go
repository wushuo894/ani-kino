package app

import (
	"context"
	"log"
	"math"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/store"
)

// startPlaybackRetries 尝试恢复退出前或断网时保存的进度。
func (a *App) startPlaybackRetries() {
	ctx, cancel := context.WithCancel(context.Background())
	a.playbackRetryStop = cancel
	a.playbackRetryDone = make(chan struct{})
	go func() {
		defer close(a.playbackRetryDone)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		// 让首屏请求先发出，再读取此前留下的进度。
		start := time.NewTimer(3 * time.Second)
		defer start.Stop()
		select {
		case <-ctx.Done():
			return
		case <-start.C:
		}
		for {
			a.retryPlaybackProgress(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// stopPlaybackRetries 取消连接和重传周期，再允许释放数据库。
func (a *App) stopPlaybackRetries() {
	if a.playbackRetryStop != nil {
		a.playbackRetryStop()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-a.playbackRetryDone:
		case <-timer.C:
		}
	}
}

// playbackReportActive 判断当前单集是否仍拥有发送顺序，避免后台操作打断正常播放。
func (a *App) playbackReportActive() bool {
	a.playbackProgressMu.Lock()
	current := a.playbackProgress
	a.playbackProgressMu.Unlock()
	if current == nil {
		return false
	}
	select {
	case <-current.done:
		return false
	default:
		return true
	}
}

// retryPlaybackProgress 补传前逐条读取新鲜的服务端进度；基准发生变化时以服务端为准。
func (a *App) retryPlaybackProgress(ctx context.Context) {
	if a.playbackReportActive() {
		return
	}
	pending, err := a.store.ListPendingPlayback(ctx, "")
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("[AniKino][Playback] 读取待上传进度失败：%s", netproxy.DiagnosticError(err))
		}
		return
	}
	for _, entry := range pending {
		if ctx.Err() != nil || a.playbackReportActive() {
			return
		}
		if entry.Base != nil {
			a.retryPlaybackEntry(ctx, entry)
		}
	}
}

// retryPlaybackEntry 核对账号、快照版本和远端基准，再尝试补发停止位置。
func (a *App) retryPlaybackEntry(ctx context.Context, pending store.PendingPlayback) {
	a.playbackSendMu.Lock()
	defer a.playbackSendMu.Unlock()
	if ctx.Err() != nil || a.playbackReportActive() {
		return
	}
	h := pending.History
	src, err := a.store.GetSource(h.SourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) || pending.Account != playbackAccount(*src) {
		return
	}
	reporter := a.playbackReporter(*src)
	if reporter == nil {
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, playbackReportTimeout)
	remote, err := a.readPlaybackBookmark(readCtx, *src, h.ItemID, h.EpisodeID)
	cancel()
	if err != nil || a.playbackReportActive() {
		return
	}
	current, err := a.store.GetPendingPlayback(ctx, h.SourceID, pending.EpisodeKey)
	if err != nil || current == nil || current.Revision != pending.Revision {
		return
	}
	if playbackAlreadySaved(h, remote) {
		pending.Base = &remote
		_ = a.store.UpdatePendingPlaybackBase(ctx, pending)
		a.confirmPlaybackProgress(pending, true, false)
		return
	}
	if !samePlaybackBookmark(pending.Base, remote) {
		a.confirmPlaybackProgress(pending, true, true)
		return
	}
	sendCtx, cancel := context.WithTimeout(ctx, playbackReportTimeout)
	defer cancel()
	if err := a.sendPlaybackReport(sendCtx, *src, reporter, playbackReport{
		pending: pending, event: "stopped", stop: true,
	}); err != nil {
		return
	}
	a.confirmPlaybackProgress(pending, true, false)
}

// playbackAlreadySaved 识别请求已被服务器接收但客户端未收到响应的情况。
func playbackAlreadySaved(h model.WatchHistoryItem, remote model.PlaybackBookmark) bool {
	if h.Completed {
		return remote.Played
	}
	return math.Abs(h.PositionSec-remote.PositionSec) < 0.01
}

// confirmPlaybackProgress 清除已处理的队列版本，通知首页和详情重新读取进度。
func (a *App) confirmPlaybackProgress(pending store.PendingPlayback, notify, discard bool) {
	removed, err := a.store.ConfirmPendingPlayback(context.Background(), pending, discard)
	if err != nil {
		log.Printf("[AniKino][Playback] 确认待上传进度失败：%s", netproxy.DiagnosticError(err))
		return
	}
	a.invalidatePlayDetailCache(pending.History.SourceID, pending.History.ItemID)
	if !removed || !notify {
		return
	}
	a.winMu.RLock()
	window := a.mainWin
	a.winMu.RUnlock()
	if window != nil && !window.IsDestroyed() {
		_ = playbackProgressSavedEvent.Emit(window, pending.History.SourceID)
	}
}
