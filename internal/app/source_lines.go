package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// sourceLineSwitchedEvent 在后台自动故障回退切换线路时向前端广播，供提示与刷新顶栏状态。
var sourceLineSwitchedEvent = mygo.NewEvent[model.SourceLineSwitchNotice]("source-line-switched")

// SupportsMultiLine 判断指定播放源类型是否支持 HTTP 多线路配置。
func supportsMultiLineSource(srcType string) bool {
	switch srcType {
	case model.SourceEmby, model.SourceJellyfin, model.SourcePlex,
		model.SourceWebDAV, model.SourceOpenList, model.SourceAniRSS:
		return true
	default:
		return false
	}
}

// syncActiveLineToSource 将当前激活线路的 URL 与代理覆盖策略同步到 MediaSource 字段上。
func syncActiveLineToSource(src *model.MediaSource) {
	if src == nil || len(src.Lines) == 0 {
		return
	}
	var active *model.SourceLine
	for i := range src.Lines {
		if src.Lines[i].ID == src.ActiveLineID {
			active = &src.Lines[i]
			break
		}
	}
	if active == nil {
		active = &src.Lines[0]
		src.ActiveLineID = active.ID
	}
	if u := strings.TrimRight(strings.TrimSpace(active.URL), "/"); u != "" {
		src.URL = u
	}
	if netproxy.IsDirectProxy(active.ProxyURL) {
		src.ProxyURL = netproxy.DirectSentinel
	} else if strings.TrimSpace(active.ProxyURL) != "" {
		src.ProxyURL = strings.TrimSpace(active.ProxyURL)
	}
}

// effectiveLineProxyAndTLS 返回某条线路探测/请求时应使用的代理与跳过 TLS 校验设置。
func effectiveLineProxyAndTLS(src model.MediaSource, line model.SourceLine) (proxyURL string, skipTLS bool) {
	skipTLS = src.SkipTLSVerify || line.SkipTLSVerify
	switch {
	case strings.TrimSpace(line.ProxyURL) == "":
		proxyURL = strings.TrimSpace(src.ProxyURL)
	case netproxy.IsDirectProxy(line.ProxyURL):
		proxyURL = netproxy.DirectSentinel
	default:
		proxyURL = strings.TrimSpace(line.ProxyURL)
	}
	return proxyURL, skipTLS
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
	if res.URL == "" || (!strings.HasPrefix(res.URL, "http://") && !strings.HasPrefix(res.URL, "https://")) {
		res.Error = "线路地址无效"
		return res
	}
	proxyURL, skipTLS := effectiveLineProxyAndTLS(src, line)
	cli := netproxy.SharedHTTPClient(proxyURL, skipTLS, 5*time.Second)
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
	// 收到任意 <500 的 HTTP 响应均说明线路可达（含 401/403/405 等服务端明确应答）
	if resp.StatusCode >= 500 {
		res.Error = fmt.Sprintf("服务端异常（HTTP %d）", resp.StatusCode)
		return res
	}
	res.OK = true
	return res
}

// TestSourceLines 并发测速指定播放源（或编辑器草稿）的全部线路，返回每条线路的连通性与延迟。
func (a *App) TestSourceLines(src model.MediaSource) ([]model.SourceLineProbeResult, error) {
	if len(src.Lines) == 0 && strings.TrimSpace(src.ID) != "" {
		if saved, err := a.store.GetSource(strings.TrimSpace(src.ID)); err == nil && saved != nil {
			src = *saved
		}
	}
	lines := src.Lines
	if len(lines) == 0 {
		if u := strings.TrimRight(strings.TrimSpace(src.URL), "/"); u != "" {
			lines = []model.SourceLine{{ID: "default", Name: "默认线路", URL: u}}
		}
	}
	if len(lines) == 0 {
		return []model.SourceLineProbeResult{}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	results := make([]model.SourceLineProbeResult, len(lines))
	var wg sync.WaitGroup
	for idx, l := range lines {
		i, line := idx, l
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = probeSourceLine(ctx, src, line)
		}()
	}
	wg.Wait()
	return results, nil
}

// SwitchSourceLine 切换指定播放源的当前激活线路，同步生效地址并清理该源旧线路缓存与代理会话。
func (a *App) SwitchSourceLine(sourceID, lineID string) (model.MediaSource, error) {
	sid := strings.TrimSpace(sourceID)
	lid := strings.TrimSpace(lineID)
	src, err := a.store.GetSource(sid)
	if err != nil || src == nil {
		return model.MediaSource{}, errors.New("未找到指定播放源")
	}
	if len(src.Lines) == 0 {
		return *src, errors.New("该播放源尚未配置多线路")
	}
	var target *model.SourceLine
	for i := range src.Lines {
		if src.Lines[i].ID == lid {
			target = &src.Lines[i]
			break
		}
	}
	if target == nil {
		return *src, errors.New("未找到指定的线路")
	}

	src.ActiveLineID = target.ID
	src.URL = strings.TrimRight(strings.TrimSpace(target.URL), "/")
	if netproxy.IsDirectProxy(target.ProxyURL) {
		src.ProxyURL = netproxy.DirectSentinel
	} else if strings.TrimSpace(target.ProxyURL) != "" {
		src.ProxyURL = strings.TrimSpace(target.ProxyURL)
	} else if netproxy.IsDirectProxy(src.ProxyURL) {
		// 从强制直连线路切回「跟随默认代理」线路时恢复为空
		src.ProxyURL = ""
	}
	if target.SkipTLSVerify {
		src.SkipTLSVerify = true
	}

	if err := a.store.SaveSource(*src); err != nil {
		return *src, err
	}
	a.countMu.Lock()
	delete(a.remoteCounts, src.ID)
	a.countMu.Unlock()
	a.invalidatePlayDetailCache(src.ID, "")
	a.invalidateStreams(src.ID)
	a.invalidateSourceAdminCache(src.ID)
	a.scheduleAutoWebDAVPush("switch-source-line")
	return *src, nil
}

// AutoSelectFastestSourceLine 并发测速指定播放源全部线路并自动切换至延迟最低的可用线路。
func (a *App) AutoSelectFastestSourceLine(sourceID string) (model.SourceLineProbeResult, error) {
	sid := strings.TrimSpace(sourceID)
	src, err := a.store.GetSource(sid)
	if err != nil || src == nil {
		return model.SourceLineProbeResult{}, errors.New("未找到指定播放源")
	}
	if len(src.Lines) < 2 {
		return model.SourceLineProbeResult{}, errors.New("该播放源至少需要配置 2 条线路才能自动择优")
	}
	results, err := a.TestSourceLines(*src)
	if err != nil {
		return model.SourceLineProbeResult{}, err
	}
	okList := make([]model.SourceLineProbeResult, 0, len(results))
	for _, r := range results {
		if r.OK {
			okList = append(okList, r)
		}
	}
	if len(okList) == 0 {
		return model.SourceLineProbeResult{}, errors.New("当前所有线路均不可达，请检查网络或代理设置")
	}
	sort.SliceStable(okList, func(i, j int) bool {
		return okList[i].LatencyMs < okList[j].LatencyMs
	})
	best := okList[0]
	if _, err := a.SwitchSourceLine(sid, best.LineID); err != nil {
		return best, err
	}
	return best, nil
}

// PlayerSwitchSourceLine 在播放过程中不断播热切当前播放源的线路，保留当前播放进度无缝续播。
func (a *App) PlayerSwitchSourceLine(lineID string) (model.SourceLine, error) {
	st := a.player.GetPlaybackState()
	if !st.Active || strings.TrimSpace(st.SourceID) == "" || strings.TrimSpace(st.ItemID) == "" {
		return model.SourceLine{}, errors.New("当前没有正在播放的视频")
	}
	updated, err := a.SwitchSourceLine(st.SourceID, lineID)
	if err != nil {
		return model.SourceLine{}, err
	}
	var activeLine model.SourceLine
	for _, l := range updated.Lines {
		if l.ID == updated.ActiveLineID {
			activeLine = l
			break
		}
	}
	resumeSec := st.PositionSec
	if resumeSec < 0 {
		resumeSec = 0
	}
	if err := a.PlayEpisodeAt(st.SourceID, st.ItemID, st.EpisodeID, st.PresetID, resumeSec); err != nil {
		return activeLine, err
	}
	return activeLine, nil
}

const autoFailoverCooldown = 60 * time.Second

// tryAutoFailoverSource 在当前激活线路请求失败且开启了 AutoFailover 时，
// 并发探测其余备用线路并自动切换至延迟最低的可用线路（同源 60 秒冷却防抖）。
func (a *App) tryAutoFailoverSource(src model.MediaSource) (model.MediaSource, bool) {
	if !src.AutoFailover || len(src.Lines) < 2 || strings.TrimSpace(src.ID) == "" {
		return src, false
	}

	now := time.Now()
	a.lineFailoverMu.Lock()
	if a.lineFailoverAt == nil {
		a.lineFailoverAt = make(map[string]time.Time)
	}
	if last, ok := a.lineFailoverAt[src.ID]; ok && now.Sub(last) < autoFailoverCooldown {
		a.lineFailoverMu.Unlock()
		return src, false
	}
	a.lineFailoverAt[src.ID] = now
	a.lineFailoverMu.Unlock()

	candidates := make([]model.SourceLine, 0, len(src.Lines)-1)
	for _, l := range src.Lines {
		if l.ID != src.ActiveLineID {
			candidates = append(candidates, l)
		}
	}
	if len(candidates) == 0 {
		return src, false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	results := make([]model.SourceLineProbeResult, len(candidates))
	var wg sync.WaitGroup
	for idx, l := range candidates {
		i, line := idx, l
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = probeSourceLine(ctx, src, line)
		}()
	}
	wg.Wait()

	okList := make([]model.SourceLineProbeResult, 0, len(results))
	for _, r := range results {
		if r.OK {
			okList = append(okList, r)
		}
	}
	if len(okList) == 0 {
		return src, false
	}
	sort.SliceStable(okList, func(i, j int) bool {
		return okList[i].LatencyMs < okList[j].LatencyMs
	})
	best := okList[0]
	updated, err := a.SwitchSourceLine(src.ID, best.LineID)
	if err != nil {
		return src, false
	}
	log.Printf("[AniKino][Failover] 播放源「%s」主线路不可达，已自动回退至线路「%s」（%dms）", src.Name, best.Name, best.LatencyMs)
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		sourceLineSwitchedEvent.Emit(w, model.SourceLineSwitchNotice{
			SourceID:   src.ID,
			SourceName: src.Name,
			LineID:     best.LineID,
			LineName:   best.Name,
			LatencyMs:  best.LatencyMs,
			Auto:       true,
		})
	}
	return updated, true
}
