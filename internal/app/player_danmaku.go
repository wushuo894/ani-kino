package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/model"
)

func danmakuAnchorKey(sourceID, itemID string, season int) string {
	return fmt.Sprintf("%s|%s|%d", strings.TrimSpace(sourceID), strings.TrimSpace(itemID), season)
}

func (a *App) saveDanmakuAnchor(sourceID, itemID string, anchor danmakuAnchor) {
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	a.saveAnchorLocked(sourceID, itemID, anchor)
}

// saveAnchorLocked 和挂载状态一起更新锚点，防止迟到的自动匹配覆盖手动结果。
func (a *App) saveAnchorLocked(sourceID, itemID string, anchor danmakuAnchor) {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(itemID) == "" ||
		strings.TrimSpace(anchor.SourceURL) == "" || anchor.EpisodeID <= 0 {
		return
	}
	key := danmakuAnchorKey(sourceID, itemID, anchor.Season)
	if a.dmAnchors == nil {
		a.dmAnchors = make(map[string]danmakuAnchor)
	}
	// 已有手动锚点时，不被非手动自动匹配覆盖
	if prev, ok := a.dmAnchors[key]; ok && prev.Manual && !anchor.Manual {
		return
	}
	a.dmAnchors[key] = anchor
	// 用户手动修正弹幕后，立即失效该作品此前按旧匹配预加载的下一集缓存
	if anchor.Manual && len(a.dmPrefetch) > 0 {
		prefix := fmt.Sprintf("%s|%s|", strings.TrimSpace(sourceID), strings.TrimSpace(itemID))
		for k := range a.dmPrefetch {
			if strings.HasPrefix(k, prefix) {
				delete(a.dmPrefetch, k)
			}
		}
	}
}

func (a *App) lookupDanmakuAnchor(sourceID, itemID string, season int) (danmakuAnchor, bool) {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(itemID) == "" {
		return danmakuAnchor{}, false
	}
	key := danmakuAnchorKey(sourceID, itemID, season)
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	anchor, ok := a.dmAnchors[key]
	return anchor, ok
}

// deriveAnchorEpisodeID 根据已有弹幕锚点与目标集的集号（或列表下标）偏移量推导目标弹幕 episodeId。
func deriveAnchorEpisodeID(anchor danmakuAnchor, targetSeason int, targetEp float64, targetIdx int) (int64, bool) {
	if anchor.EpisodeID <= 0 || strings.TrimSpace(anchor.SourceURL) == "" || anchor.Season != targetSeason {
		return 0, false
	}
	var (
		delta int64
		ok    bool
	)
	if anchor.Episode > 0 && targetEp > 0 {
		// 小数集（如 12.5 总集篇/SP）编号通常不连续，放弃偏移推导交由正常匹配处理
		if math.Trunc(anchor.Episode) != anchor.Episode || math.Trunc(targetEp) != targetEp {
			return 0, false
		}
		delta = int64(targetEp - anchor.Episode)
		ok = true
	} else if anchor.EpIndex >= 0 && targetIdx >= 0 {
		delta = int64(targetIdx - anchor.EpIndex)
		ok = true
	}
	if !ok {
		return 0, false
	}
	// 防止异常超大跨度误命中无关剧集
	if delta > 200 || delta < -200 {
		return 0, false
	}
	derived := anchor.EpisodeID + delta
	if derived <= 0 {
		return 0, false
	}
	return derived, true
}

func buildDanmakuFetchQuery(item model.MediaItem, ep model.EpisodeItem) danmaku.FetchQuery {
	fileName := strings.TrimSpace(ep.FileName)
	if fileName == "" && strings.TrimSpace(ep.FilePath) != "" {
		fileName = filepath.Base(strings.TrimSpace(ep.FilePath))
	}
	filePath := ""
	if p := strings.TrimSpace(ep.FilePath); p != "" &&
		!strings.HasPrefix(p, "http://") && !strings.HasPrefix(p, "https://") {
		filePath = p
	}
	durationSec := 0
	if ep.DurationSec > 0 {
		durationSec = int(math.Round(ep.DurationSec))
	}
	return danmaku.FetchQuery{
		Title:         item.Title,
		Year:          item.Year,
		Season:        ep.Season,
		Episode:       ep.Episode,
		EpisodeTitle:  ep.EpisodeTitle,
		FileName:      fileName,
		FilePath:      filePath,
		FileSize:      ep.FileSize,
		VideoDuration: durationSec,
		MediaType:     item.MediaType,
	}
}

func buildDanmakuOptions(cfg model.AppSettings, offsetSec float64) danmaku.Options {
	return danmaku.Options{
		FontSize:      cfg.DanmakuFontSize,
		Opacity:       cfg.DanmakuOpacity,
		OffsetSec:     offsetSec,
		AreaPct:       cfg.DanmakuAreaPct,
		Speed:         cfg.DanmakuSpeed,
		BlockTop:      cfg.DanmakuBlockTop,
		BlockBottom:   cfg.DanmakuBlockBottom,
		BlockScroll:   cfg.DanmakuBlockScroll,
		BlockKeywords: cfg.DanmakuBlockKeywords,
	}
}

// PlayerToggleDanmaku 实时开关当前播放的弹幕显示。
func (a *App) PlayerToggleDanmaku() (bool, error) {
	return a.player.ToggleDanmaku()
}

// PlayerLoadLocalSubtitle 弹出文件选择器并临时挂载当前内核兼容的外挂字幕。
func (a *App) PlayerLoadLocalSubtitle() (string, error) {
	picked, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择本地字幕文件",
		Directory: false,
		Filters:   []mygo.FileFilter{{Name: "字幕文件", Extensions: model.SubtitleFileExtensions()}},
	})
	if err != nil || len(picked) == 0 {
		return "", err
	}
	if err := a.player.LoadExternalSubtitle(picked[0]); err != nil {
		return "", err
	}
	return filepath.Base(picked[0]), nil
}

// danmakuRequest 同时区分播放实例和同一集内的多次手动操作。
type danmakuRequest struct {
	token <-chan struct{}
	seq   uint64
}

// beginDM 手动请求优先，先使旧请求失效再执行网络或文件操作。
func (a *App) beginDM() danmakuRequest {
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	a.dmRequest.seq++
	return a.dmRequest
}

// setDMStatus 过期任务不能更新加载提示。
func (a *App) setDMStatus(req danmakuRequest, status string) {
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	if req == a.dmRequest {
		a.player.SetDanmakuStatus(req.token, status)
	}
}

// applyDM 在同一个临界区校验请求、发布弹幕数据至 Canvas 渲染层并记录来源；网络请求在锁外完成。
func (a *App) applyDM(req danmakuRequest, comments []danmaku.Comment, xml, src, key string, id int64, manual bool, offset float64, match model.DanmakuMatchInfo) error {
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	if req != a.dmRequest || req.token == nil {
		return context.Canceled
	}
	if match.EpisodeID <= 0 && id > 0 {
		match.EpisodeID = id
	}
	matchCopy := match
	nextVer := a.curDmVersion + 1
	if err := a.player.PublishDanmaku(req.token, len(comments), true, nextVer, &matchCopy); err != nil {
		return err
	}
	a.curDmVersion = nextVer
	a.curDmComments = comments
	a.curDmMatch = &matchCopy
	a.curDmXML, a.curDmAPIURL, a.curDmAPIKey, a.curDmAPIEp, a.curDmOffset = xml, src, key, id, offset
	if id > 0 {
		a.saveAnchorLocked(a.curDmSourceID, a.curDmItemID, danmakuAnchor{
			SourceName: matchCopy.SourceName,
			SourceURL:  src,
			APIKey:     key,
			AnimeTitle: matchCopy.AnimeTitle,
			EpisodeID:  id,
			Season:     a.curDmSeason,
			Episode:    a.curDmEpisode,
			EpIndex:    a.curDmEpIndex,
			Manual:     manual,
		})
	}
	return nil
}

// PlayerGetDanmakuPayload 返回当前播放分集经屏蔽规则过滤后的弹幕数据与渲染样式，供前端 Canvas 弹幕层渲染。
func (a *App) PlayerGetDanmakuPayload() model.PlayerDanmakuPayload {
	cfg, _ := a.GetSettings()
	opts := buildDanmakuOptions(cfg, 0)
	st := a.player.GetPlaybackState()

	a.dmMu.Lock()
	ver := a.curDmVersion
	offset := a.curDmOffset
	raw := a.curDmComments
	var matchCopy *model.DanmakuMatchInfo
	if a.curDmMatch != nil {
		cp := *a.curDmMatch
		matchCopy = &cp
	}
	a.dmMu.Unlock()

	filtered := danmaku.FilterComments(raw, opts)
	items := make([]model.DanmakuComment, len(filtered))
	for i, c := range filtered {
		items[i] = model.DanmakuComment{
			TimeSec: c.TimeSec,
			Mode:    c.Mode,
			Color:   c.Color,
			Text:    c.Text,
		}
	}
	fontSize := opts.FontSize
	if fontSize < 24 || fontSize > 64 {
		fontSize = 38
	}
	opacity := opts.Opacity
	if opacity < 20 || opacity > 100 {
		opacity = 80
	}
	areaPct := opts.AreaPct
	if areaPct < 25 || areaPct > 100 {
		areaPct = 50
	}
	speed := opts.Speed
	if speed < 0.5 || speed > 2.0 {
		speed = 1.0
	}
	return model.PlayerDanmakuPayload{
		Version:   ver,
		Visible:   st.DanmakuVisible,
		OffsetSec: offset,
		FontSize:  fontSize,
		Opacity:   opacity,
		AreaPct:   areaPct,
		Speed:     speed,
		Match:     matchCopy,
		Comments:  items,
	}
}

// PlayerLoadLocalDanmaku 弹出文件选择器临时挂载本地 XML 弹幕文件并立即叠加显示。
func (a *App) PlayerLoadLocalDanmaku() (int, error) {
	req := a.beginDM()
	defer a.setDMStatus(req, "empty")
	picked, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择本地 XML 弹幕文件",
		Directory: false,
		Filters:   []mygo.FileFilter{{Name: "XML 弹幕", Extensions: []string{"xml"}}},
	})
	if err != nil || len(picked) == 0 {
		return 0, err
	}
	comments, err := danmaku.ParseXMLFile(picked[0])
	if err != nil {
		return 0, err
	}
	if len(comments) == 0 {
		return 0, errors.New("所选 XML 文件中未解析到有效弹幕")
	}
	localMatch := model.DanmakuMatchInfo{
		SourceName:   "本地弹幕",
		EpisodeTitle: filepath.Base(picked[0]),
		MatchMode:    "local",
	}
	if err := a.applyDM(req, comments, picked[0], "", "", 0, false, 0, localMatch); err != nil {
		return 0, err
	}
	return len(comments), nil
}

// PlayerSearchDanmaku 聚合所有已启用的在线弹幕源按关键词搜索番剧与分集列表。
func (a *App) PlayerSearchDanmaku(keyword string) ([]model.DanmakuSearchEpisode, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}
	cfg, _ := a.GetSettings()
	sources := collectEnabledDanmakuSources(cfg)
	if len(sources) == 0 {
		return nil, errors.New("尚未启用任何在线弹幕 API 源，请先在「设置 → 播放与弹幕」中添加")
	}
	dmTimeout := danmakuAPITimeout(cfg)
	results := make([][]model.DanmakuSearchEpisode, len(sources))
	var wg sync.WaitGroup
	for idx, src := range sources {
		i, s := idx, src
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
			defer cancel()
			cli := danmaku.NewClientWithTimeout(s.URL, s.APIKey, dmTimeout)
			if list, err := cli.SearchEpisodes(ctx, s.Name, keyword); err == nil {
				results[i] = list
			}
		}()
	}
	wg.Wait()
	out := make([]model.DanmakuSearchEpisode, 0, 32)
	for _, batch := range results {
		if len(batch) > 0 {
			out = append(out, batch...)
		}
	}
	return out, nil
}

// PlayerApplyRemoteDanmaku 手动选中指定在线弹幕分集并立即加载叠加。
func (a *App) PlayerApplyRemoteDanmaku(sourceURL, apiKey string, episodeID int64, sourceName, animeTitle, episodeTitle string) (int, error) {
	req := a.beginDM()
	defer a.setDMStatus(req, "empty")
	cfg, _ := a.GetSettings()
	dmTimeout := danmakuAPITimeout(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
	defer cancel()
	cli := danmaku.NewClientWithTimeout(sourceURL, apiKey, dmTimeout)
	comments, err := cli.FetchCommentsByID(ctx, episodeID)
	if err != nil {
		return 0, err
	}
	if len(comments) == 0 {
		return 0, errors.New("该分集暂无可用弹幕")
	}
	manualMatch := model.DanmakuMatchInfo{
		SourceName:   strings.TrimSpace(sourceName),
		AnimeTitle:   strings.TrimSpace(animeTitle),
		EpisodeTitle: strings.TrimSpace(episodeTitle),
		EpisodeID:    episodeID,
		MatchMode:    "manual",
	}
	if err := a.applyDM(req, comments, "", sourceURL, apiKey, episodeID, true, 0, manualMatch); err != nil {
		return 0, err
	}
	return len(comments), nil
}

// PlayerSetDanmakuOffset 实时调整当前弹幕的时间轴偏移（秒），前端 Canvas 层即时生效。
func (a *App) PlayerSetDanmakuOffset(offsetSec float64) error {
	a.dmMu.Lock()
	if len(a.curDmComments) == 0 || a.dmRequest.token == nil {
		a.dmMu.Unlock()
		return errors.New("请先通过「搜索弹幕」或「加载本地弹幕」挂载弹幕后再调整偏移")
	}
	a.curDmOffset = offsetSec
	a.curDmVersion++
	ver := a.curDmVersion
	tok := a.dmRequest.token
	a.dmMu.Unlock()
	return a.player.BumpDanmakuVersion(tok, ver)
}

// TestDanmakuAPI 检测在线弹幕 API 地址与密钥的连通性。
func (a *App) TestDanmakuAPI(apiURL, apiKey string) error {
	cfg, _ := a.GetSettings()
	dmTimeout := danmakuAPITimeout(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
	defer cancel()
	return danmaku.NewClientWithTimeout(apiURL, apiKey, dmTimeout).TestConnection(ctx)
}

func danmakuAPITimeout(cfg model.AppSettings) time.Duration {
	sec := cfg.DanmakuAPITimeoutSec
	if sec <= 0 {
		sec = 15
	}
	if sec < 3 {
		sec = 3
	}
	if sec > 60 {
		sec = 60
	}
	return time.Duration(sec) * time.Second
}

// isDanmakuDisabledForItem 判断指定作品所属媒体库是否被用户加入了「禁用自动弹幕」列表。
// 当用户未禁用当前播放源的任何媒体库时直接 O(1) 返回 false，不产生任何网络请求。
func (a *App) isDanmakuDisabledForItem(cfg model.AppSettings, src model.MediaSource, item model.MediaItem) bool {
	if len(cfg.DanmakuDisabledShelves) == 0 || item.SourceID == "" {
		return false
	}
	prefix := item.SourceID + ":"
	disabledSet := make(map[string]bool)
	hasForSource := false
	for _, k := range cfg.DanmakuDisabledShelves {
		if strings.HasPrefix(k, prefix) {
			hasForSource = true
			disabledSet[k] = true
		}
	}
	if !hasForSource {
		return false
	}

	// 1. 本地 / 远程文件系统源：直接根据 DirPath 与 LocalPaths 离线算出 shelfID
	if isLocalIndexedSource(src.Type) {
		shelfID := resolveLocalShelfID(src, item.DirPath)
		return disabledSet[prefix+shelfID]
	}

	// 2. ANI-RSS 源：虚拟视图统一按 sourceId:all 开关
	if src.Type == model.SourceAniRSS {
		return disabledSet[prefix+"all"]
	}

	// 3. Plex 源：详情已自带 LibraryID（librarySectionID）
	if src.Type == model.SourcePlex {
		if item.LibraryID != "" {
			return disabledSet[prefix+item.LibraryID]
		}
		return false
	}

	// 4. Emby / Jellyfin 源：先查内存缓存，未命中再查一次 /Items/{id}/Ancestors 并缓存
	if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
		if item.LibraryID != "" {
			return disabledSet[prefix+item.LibraryID]
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		libID := a.embyItemLibraryID(ctx, src, item.ID)
		return libID != "" && disabledSet[prefix+libID]
	}
	return false
}

// embyItemLibraryID 复用已确认的作品媒体库归属，查询失败时保留后续重试机会。
func (a *App) embyItemLibraryID(ctx context.Context, src model.MediaSource, itemID string) string {
	cacheKey := src.ID + ":" + itemID
	a.itemLibMu.RLock()
	libID := a.itemLibCache[cacheKey]
	a.itemLibMu.RUnlock()
	if libID != "" || a.emby == nil {
		return libID
	}
	libID, err := a.emby.GetItemLibraryID(ctx, src, itemID)
	if err != nil || libID == "" {
		return ""
	}
	a.itemLibMu.Lock()
	if a.itemLibCache == nil {
		a.itemLibCache = make(map[string]string)
	}
	a.itemLibCache[cacheKey] = libID
	a.itemLibMu.Unlock()
	return libID
}

// resolveLocalShelfID 根据本地或远程文件系统源的根目录列表计算作品归属的媒体库货架 ID。
func resolveLocalShelfID(src model.MediaSource, dirPath string) string {
	if len(src.LocalPaths) == 0 {
		return fmt.Sprintf("local-dir:%s:all", src.ID)
	}
	idx := matchLocalRootIndex(dirPath, src.LocalPaths)
	if idx >= 0 {
		return fmt.Sprintf("local-dir:%s:%d", src.ID, idx)
	}
	return fmt.Sprintf("local-dir:%s:other", src.ID)
}
