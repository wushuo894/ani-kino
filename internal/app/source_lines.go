package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/store"
)

// sourceLineSwitchedEvent 在后台自动故障回退切换线路时向前端广播，供提示与刷新顶栏状态。
var sourceLineSwitchedEvent = mygo.NewEvent[model.SourceLineSwitchNotice]("source-line-switched")

// prepareSourceLines 统一保存、连通性测试和目录浏览使用的线路草稿。
func prepareSourceLines(src *model.MediaSource) error {
	if !model.SupportsSourceLines(src.Type) {
		src.Lines, src.ActiveLineID, src.AutoFailover = nil, "", false
		return nil
	}
	for _, line := range src.Lines {
		if raw := strings.TrimSpace(line.URL); raw != "" {
			if !validLineURL(raw) {
				return fmt.Errorf("线路「%s」的地址必须是有效的 HTTP 或 HTTPS 地址", line.Name)
			}
		}
	}
	src.Lines, src.ActiveLineID = store.NormalizeSourceLines(src.Lines, src.ActiveLineID)
	if len(src.Lines) < 2 {
		src.AutoFailover = false
	}
	for _, line := range src.Lines {
		if line.ID == src.ActiveLineID {
			src.URL = line.URL
			break
		}
	}
	return nil
}

// validLineURL 排除无法作为媒体服务基础地址的 URL。
func validLineURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") &&
		u.Hostname() != "" && u.Fragment == "" && u.RawQuery == "" && u.User == nil
}

// sourceOnLine 构造某条线路的请求配置，代理和 TLS 基础配置仍由播放源持有。
func sourceOnLine(src model.MediaSource, line model.SourceLine) model.MediaSource {
	src.ActiveLineID = line.ID
	src.URL = line.URL
	return src
}

func probeEndpointForSource(srcType, baseURL string) (method string, endpoint string) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	switch srcType {
	case model.SourceEmby, model.SourceJellyfin:
		return http.MethodGet, base + "/System/Info/Public"
	case model.SourcePlex:
		return http.MethodGet, base + "/identity"
	case model.SourceOpenList:
		return http.MethodGet, base + "/api/public/settings"
	default:
		return http.MethodHead, base + "/"
	}
}

func probeSourceLine(ctx context.Context, src model.MediaSource, line model.SourceLine) model.SourceLineProbeResult {
	res := model.SourceLineProbeResult{
		LineID: line.ID,
		Name:   line.Name,
		URL:    strings.TrimRight(strings.TrimSpace(line.URL), "/"),
	}
	if !validLineURL(res.URL) {
		res.Error = "线路地址无效"
		return res
	}
	skipTLS := src.SkipTLSVerifyForLine(line)
	cli := netproxy.SharedHTTPClient(skipTLS, 5*time.Second)
	method, endpoint := probeEndpointForSource(src.Type, res.URL)

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := cli.Do(req)
	if err != nil {
		res.Error = "连接超时或不可达"
		return res
	}
	resp.Body.Close()
	elapsed := time.Since(start).Milliseconds()
	if elapsed < 1 {
		elapsed = 1
	}
	res.LatencyMs = elapsed
	// 只有成功应答的服务入口才能参与选线。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.Error = fmt.Sprintf("线路探测失败（HTTP %d）", resp.StatusCode)
		return res
	}
	res.OK = true
	return res
}

// probeLines 并发测量实际服务连接，按成功与延迟排序供自动选线复用。
func (a *App) probeLines(ctx context.Context, src model.MediaSource, lines []model.SourceLine) []model.SourceLineProbeResult {
	results := make([]model.SourceLineProbeResult, len(lines))
	var wg sync.WaitGroup
	for i, line := range lines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = a.probeLine(ctx, src, line)
		}()
	}
	wg.Wait()
	return results
}

// probeLine 在具备登录凭据时验证媒体服务本身，编辑草稿可先做公开端点探测。
func (a *App) probeLine(ctx context.Context, src model.MediaSource, line model.SourceLine) model.SourceLineProbeResult {
	hasCredentials := src.Token != "" || src.APIKey != "" || src.Username != "" || src.Type == model.SourceWebDAV
	if a.registry == nil || !hasCredentials || !validLineURL(line.URL) {
		return probeSourceLine(ctx, src, line)
	}
	provider, err := a.registry.Get(src.Type)
	if err != nil {
		return probeSourceLine(ctx, src, line)
	}
	result := model.SourceLineProbeResult{LineID: line.ID, Name: line.Name, URL: line.URL}
	start := time.Now()
	candidate := sourceOnLine(src, line)
	var tested model.MediaSource
	if (src.Type == model.SourceEmby || src.Type == model.SourceJellyfin) && a.emby != nil {
		// 线路测速只验证可用性，避免为每条备用线路重复识别服务器能力。
		if src.UserID != "" && (src.Token != "" || src.APIKey != "") {
			err = a.emby.VerifyLineUser(ctx, candidate)
		} else {
			err = a.emby.Authenticate(ctx, &candidate)
		}
	} else {
		tested, err = provider.TestConnection(ctx, candidate)
	}
	result.LatencyMs = max(1, time.Since(start).Milliseconds())
	if err != nil {
		result.Error = err.Error()
		return result
	}
	if src.Type == model.SourcePlex && src.UserID != "" && tested.UserID != src.UserID {
		result.Error = "该线路指向不同的 Plex 服务器"
		return result
	}
	result.OK = true
	return result
}

// TestSourceLines 并发测速指定播放源或编辑草稿中的线路。
func (a *App) TestSourceLines(src model.MediaSource) ([]model.SourceLineProbeResult, error) {
	lines := src.Lines
	if len(lines) == 0 && strings.TrimSpace(src.URL) != "" {
		lines = []model.SourceLine{{ID: "default", Name: "默认线路", URL: strings.TrimSpace(src.URL)}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	return a.probeLines(ctx, src, lines), nil
}

// SwitchSourceLine 保存手动选择的线路，并清理依赖旧入口的缓存。
func (a *App) SwitchSourceLine(sourceID, lineID string) (model.MediaSource, error) {
	a.lineFailoverMu.Lock()
	defer a.lineFailoverMu.Unlock()
	src, err := a.store.GetSource(strings.TrimSpace(sourceID))
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return model.MediaSource{}, errors.New("未找到指定播放源")
	}
	return a.switchSourceLineLocked(*src, strings.TrimSpace(lineID))
}

// switchSourceLineLocked 在持有线路锁时持久化切换，保留源级代理和 TLS 配置。
func (a *App) switchSourceLineLocked(src model.MediaSource, lineID string) (model.MediaSource, error) {
	for _, line := range src.Lines {
		if line.ID != lineID || !validLineURL(line.URL) || !model.SupportsSourceLines(src.Type) {
			continue
		}
		if src.ActiveLineID == line.ID {
			return src, nil
		}
		updated := sourceOnLine(src, line)
		if err := a.store.SaveSourceLine(updated); err != nil {
			return src, err
		}
		a.countMu.Lock()
		delete(a.remoteCounts, src.ID)
		a.countMu.Unlock()
		a.invalidatePlayDetailCache(src.ID, "")
		a.invalidateStreams(src.ID)
		a.invalidateSourceAdminCache(src.ID)
		return updated, nil
	}
	return src, errors.New("未找到有效的目标线路")
}

// sameSourceLineState 防止旧测速结果覆盖更新后的线路选择或配置。
func sameSourceLineState(a, b model.MediaSource) bool {
	return a.UpdatedAt == b.UpdatedAt && a.ActiveLineID == b.ActiveLineID && a.URL == b.URL &&
		a.ProxyURL == b.ProxyURL && a.SkipTLSVerify == b.SkipTLSVerify && slices.Equal(a.Lines, b.Lines)
}

// sortLineProbes 按延迟排序，同延迟保持配置顺序。
func sortLineProbes(results []model.SourceLineProbeResult) {
	sort.SliceStable(results, func(i, j int) bool { return results[i].LatencyMs < results[j].LatencyMs })
}

// AutoSelectFastestSourceLine 测速后激活响应最快的可用线路。
func (a *App) AutoSelectFastestSourceLine(sourceID string) (model.SourceLineProbeResult, error) {
	src, err := a.store.GetSource(strings.TrimSpace(sourceID))
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return model.SourceLineProbeResult{}, errors.New("未找到指定播放源")
	}
	if len(src.Lines) < 2 {
		return model.SourceLineProbeResult{}, errors.New("该播放源至少需要配置 2 条线路才能自动择优")
	}
	results, err := a.TestSourceLines(*src)
	if err != nil {
		return model.SourceLineProbeResult{}, err
	}
	sortLineProbes(results)
	for _, result := range results {
		if !result.OK {
			continue
		}
		a.lineFailoverMu.Lock()
		current, err := a.store.GetSource(src.ID)
		if err == nil && current != nil && sameSourceLineState(*src, *current) {
			_, err = a.switchSourceLineLocked(*current, result.LineID)
		} else {
			err = errors.New("测速期间线路已更新，请重新测速")
		}
		a.lineFailoverMu.Unlock()
		return result, err
	}
	return model.SourceLineProbeResult{}, errors.New("当前所有线路均未通过连接测试")
}

// PlayerSwitchSourceLine 验证目标线路后按当前进度续播，起播失败时恢复原线路。
func (a *App) PlayerSwitchSourceLine(lineID string) (model.SourceLine, error) {
	expectedSession := a.player.CurrentSession()
	st := a.player.GetPlaybackState()
	if !st.Active || strings.TrimSpace(st.SourceID) == "" || strings.TrimSpace(st.ItemID) == "" {
		return model.SourceLine{}, errors.New("当前没有正在播放的视频")
	}
	src, err := a.store.GetSource(st.SourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return model.SourceLine{}, errors.New("未找到指定播放源")
	}
	lineID = strings.TrimSpace(lineID)
	idx := slices.IndexFunc(src.Lines, func(line model.SourceLine) bool { return line.ID == lineID })
	if idx < 0 {
		return model.SourceLine{}, errors.New("未找到指定的线路")
	}
	line := src.Lines[idx]
	if a.playingOffline.Load() {
		return model.SourceLine{}, errors.New("当前播放的是已下载文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.verifyPlaybackLine(ctx, sourceOnLine(*src, line), st.ItemID, st.EpisodeID); err != nil {
		return model.SourceLine{}, err
	}
	latest := a.player.GetPlaybackState()
	if !a.player.IsCurrent(expectedSession) || !latest.Active ||
		latest.SourceID != st.SourceID || latest.ItemID != st.ItemID || latest.EpisodeID != st.EpisodeID {
		return model.SourceLine{}, context.Canceled
	}
	a.lineFailoverMu.Lock()
	current, err := a.store.GetSource(src.ID)
	if err != nil || current == nil || !sameSourceLineState(*src, *current) {
		a.lineFailoverMu.Unlock()
		return model.SourceLine{}, errors.New("线路已更新，请重新选择")
	}
	updated, err := a.switchSourceLineLocked(*current, line.ID)
	a.lineFailoverMu.Unlock()
	if err != nil {
		return model.SourceLine{}, err
	}
	seq, ok := a.player.BeginPlaybackIfCurrent(expectedSession)
	if !ok {
		a.restorePlaybackLine(updated, src.ActiveLineID)
		return model.SourceLine{}, context.Canceled
	}
	if err := a.playEpisodeWithRecovery(seq, st.SourceID, st.ItemID, st.EpisodeID, st.PresetID, max(0, latest.PositionSec), false, false); err != nil {
		a.restorePlaybackLine(updated, src.ActiveLineID)
		return model.SourceLine{}, err
	}
	if err := a.waitForSwitchedPlayback(seq); err != nil {
		a.restorePlaybackLine(updated, src.ActiveLineID)
		if !errors.Is(err, context.Canceled) && a.player.IsCurrent(seq) {
			go func() {
				_ = a.playEpisode(seq, st.SourceID, st.ItemID, st.EpisodeID, st.PresetID, max(0, latest.PositionSec))
			}()
		}
		return model.SourceLine{}, err
	}
	a.emitSourceLineChange(*src, model.SourceLineProbeResult{LineID: line.ID, Name: line.Name}, false)
	return line, nil
}

// waitForSwitchedPlayback 等待 libmpv 完成新线路起播，避免在加载命令入队时报告成功。
func (a *App) waitForSwitchedPlayback(seq uint64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if !a.player.IsCurrent(seq) {
			return context.Canceled
		}
		state := a.player.GetPlaybackState()
		if state.PlaybackReady {
			return nil
		}
		if !state.Active {
			return errors.New("新线路未能起播")
		}
		select {
		case <-ctx.Done():
			return errors.New("等待新线路起播超时")
		case <-ticker.C:
		}
	}
}

// restorePlaybackLine 仅在没有其他线路选择时撤销失败的手动切换。
func (a *App) restorePlaybackLine(switched model.MediaSource, previous string) {
	a.lineFailoverMu.Lock()
	defer a.lineFailoverMu.Unlock()
	current, err := a.store.GetSource(switched.ID)
	if err == nil && current != nil && current.ActiveLineID == switched.ActiveLineID &&
		current.URL == switched.URL && slices.Equal(current.Lines, switched.Lines) {
		if _, restoreErr := a.switchSourceLineLocked(*current, previous); restoreErr != nil {
			log.Printf("[AniKino][Player] 恢复原线路失败：%v", restoreErr)
		}
	}
}

const autoFailoverCooldown = 60 * time.Second

type lineFailoverAttempt struct {
	done       chan struct{}
	retryAfter time.Time
	failedLine string
}

// recoverSourceLine 按延迟尝试候选线路，原操作成功后才持久化激活线路。
func (a *App) recoverSourceLine(ctx context.Context, src model.MediaSource, cause error, retry func(context.Context, model.MediaSource) error) bool {
	if !netproxy.IsConnectionFailure(cause) || !src.AutoFailover || len(src.Lines) < 2 || src.ID == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	for ctx.Err() == nil {
		a.lineFailoverMu.Lock()
		current, err := a.store.GetSource(src.ID)
		if err != nil || current == nil || !current.AutoFailover || !a.isSourceVisible(*current) {
			a.lineFailoverMu.Unlock()
			return false
		}
		if !sameSourceLineState(src, *current) {
			a.lineFailoverMu.Unlock()
			return retry(ctx, *current) == nil
		}
		if previous := a.lineFailovers[src.ID]; previous != nil {
			if previous.done != nil {
				done := previous.done
				a.lineFailoverMu.Unlock()
				select {
				case <-ctx.Done():
					return false
				case <-done:
					continue
				}
			}
			if previous.failedLine == src.ActiveLineID && time.Now().Before(previous.retryAfter) {
				a.lineFailoverMu.Unlock()
				return false
			}
		}
		attempt := &lineFailoverAttempt{done: make(chan struct{}), failedLine: src.ActiveLineID}
		if a.lineFailovers == nil {
			a.lineFailovers = make(map[string]*lineFailoverAttempt)
		}
		a.lineFailovers[src.ID] = attempt
		a.lineFailoverMu.Unlock()
		switched := a.trySourceLineCandidates(ctx, src, retry)
		a.lineFailoverMu.Lock()
		close(attempt.done)
		attempt.done = nil
		if ctx.Err() != context.Canceled {
			attempt.retryAfter = time.Now().Add(autoFailoverCooldown)
		}
		a.lineFailoverMu.Unlock()
		return switched
	}
	return false
}

// trySourceLineCandidates 只提交仍对应原线路状态、且通过业务请求验证的候选。
func (a *App) trySourceLineCandidates(ctx context.Context, src model.MediaSource, retry func(context.Context, model.MediaSource) error) bool {
	candidates := make([]model.SourceLine, 0, len(src.Lines)-1)
	for _, line := range src.Lines {
		if line.ID != src.ActiveLineID {
			candidates = append(candidates, line)
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	results := a.probeLines(probeCtx, src, candidates)
	cancel()
	sortLineProbes(results)
	for _, result := range results {
		if !result.OK || ctx.Err() != nil {
			continue
		}
		idx := slices.IndexFunc(candidates, func(line model.SourceLine) bool { return line.ID == result.LineID })
		candidate := sourceOnLine(src, candidates[idx])
		if retry(ctx, candidate) != nil {
			continue
		}
		a.lineFailoverMu.Lock()
		current, err := a.store.GetSource(src.ID)
		if err != nil || current == nil || !a.isSourceVisible(*current) || ctx.Err() != nil {
			a.lineFailoverMu.Unlock()
			return false
		}
		if !sameSourceLineState(src, *current) || !current.AutoFailover {
			a.lineFailoverMu.Unlock()
			return current.ActiveLineID != src.ActiveLineID && retry(ctx, *current) == nil
		}
		_, err = a.switchSourceLineLocked(*current, result.LineID)
		a.lineFailoverMu.Unlock()
		if err != nil {
			return false
		}
		a.notifySourceFailover(src, result)
		return true
	}
	return false
}

// notifySourceFailover 仅在线路切换成功后刷新界面。
func (a *App) notifySourceFailover(src model.MediaSource, best model.SourceLineProbeResult) {
	log.Printf("[AniKino][Failover] 播放源「%s」已回退至线路「%s」（%dms）", src.Name, best.Name, best.LatencyMs)
	a.emitSourceLineChange(src, best, true)
}

// emitSourceLineChange 通知播放器和顶栏重新读取当前线路。
func (a *App) emitSourceLineChange(src model.MediaSource, line model.SourceLineProbeResult, auto bool) {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		sourceLineSwitchedEvent.Emit(w, model.SourceLineSwitchNotice{
			SourceID: src.ID, SourceName: src.Name, LineID: line.LineID,
			LineName: line.Name, LatencyMs: line.LatencyMs, Auto: auto,
		})
	}
}

// readHistoryWithSourceLine reserves part of the overall history deadline for a standby line.
func readHistoryWithSourceLine[T any](a *App, src model.MediaSource, timeout time.Duration, request func(context.Context, model.MediaSource) (T, error)) (T, model.MediaSource, error) {
	return readWithinSourceLineBudget(context.Background(), a, src, timeout, request)
}

// readWithinSourceLineBudget shares one deadline between the active line and standby validation.
func readWithinSourceLineBudget[T any](parent context.Context, a *App, src model.MediaSource, timeout time.Duration, request func(context.Context, model.MediaSource) (T, error)) (T, model.MediaSource, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	if !src.AutoFailover || len(src.Lines) < 2 {
		value, err := request(ctx, src)
		return value, src, err
	}
	deadline, _ := ctx.Deadline()
	initial, stop := context.WithTimeout(ctx, time.Until(deadline)/2)
	value, err := request(initial, src)
	stop()
	if err == nil {
		return value, src, nil
	}
	var result T
	var selected model.MediaSource
	if a.recoverSourceLine(ctx, src, err, func(ctx context.Context, candidate model.MediaSource) error {
		var retryErr error
		result, retryErr = request(ctx, candidate)
		selected = candidate
		return retryErr
	}) {
		return result, selected, nil
	}
	return value, src, err
}

// requestWithSourceLine 执行只读操作，并在网络故障时用同一操作验证备用线路。
func requestWithSourceLine[T any](a *App, src model.MediaSource, timeout time.Duration, request func(context.Context, model.MediaSource) (T, error)) (T, model.MediaSource, error) {
	return requestWithSourceLineContext(context.Background(), a, src, timeout, request)
}

// requestWithSourceLineContext 允许页面取消当前线路请求和备用线路验证。
func requestWithSourceLineContext[T any](parent context.Context, a *App, src model.MediaSource, timeout time.Duration, request func(context.Context, model.MediaSource) (T, error)) (T, model.MediaSource, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	value, err := request(ctx, src)
	cancel()
	if err == nil {
		return value, src, nil
	}
	var recovered T
	var selected model.MediaSource
	if a.recoverSourceLine(parent, src, err, func(ctx context.Context, candidate model.MediaSource) error {
		var retryErr error
		recovered, retryErr = request(ctx, candidate)
		selected = candidate
		return retryErr
	}) {
		return recovered, selected, nil
	}
	return value, src, err
}
