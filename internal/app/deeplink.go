package app

import (
	"errors"
	"fmt"
	"log"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/source/local"
)

// ---- anikino:// 自定义 URL Scheme 唤起与直链播放 ----

// ParseDeepLink 解析 anikino:// 协议链接：
//   - anikino://play?url=<视频直链或本地路径>&title=<标题>&sub=<外挂字幕>&pos=<起始秒数>&preset=<画质预设>
//   - anikino://open?source=<sourceId或anirss>&item=<itemId>&season=<季>&episode=<集>&pos=<秒>&autoplay=1
//   - anikino://open?tmdbId=<id>&type=<movie|series>&season=<季>&episode=<集>&pos=<秒>
//   - anikino://open?bangumiId=<id>&season=<季>&episode=<集>&pos=<秒>
//   - anikino://search?q=<关键词>
//   - anikino://go/<home|library|favorites|history|sources|settings|plugins|downloads>
//   - anikino://plugin/install?id=<插件ID> 或 ?url=<https://...akpkg>
//   - anikino://source/add?id=<可选媒体源ID>&type=<源类型>&name=<名称>&url=<地址>&username=<用户名>&password=<密码>&apiKey=<API Key>&token=<Token>（仅预填）
//   - anikino://control/<toggle|play|pause|next|prev|seek|mute|volume|stop>
func ParseDeepLink(rawURL string) (*model.DeepLinkAction, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("无效的协议链接：%w", err)
	}
	if !strings.EqualFold(u.Scheme, "anikino") {
		return nil, fmt.Errorf("不支持的协议：%s", u.Scheme)
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	subPath := strings.ToLower(strings.Trim(u.Path, "/"))
	if host == "" && subPath != "" {
		parts := strings.SplitN(subPath, "/", 2)
		host = parts[0]
		if len(parts) > 1 {
			subPath = parts[1]
		} else {
			subPath = ""
		}
	}

	q := u.Query()
	firstNonEmpty := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(q.Get(k)); v != "" {
				return v
			}
		}
		return ""
	}

	act := &model.DeepLinkAction{
		Action: host,
		URL:    strings.TrimSpace(q.Get("url")),
		Title:  strings.TrimSpace(q.Get("title")),
		SubURL: strings.TrimSpace(q.Get("sub")),
		Preset: strings.TrimSpace(q.Get("preset")),
		Source: strings.TrimSpace(q.Get("source")),
		ItemID: strings.TrimSpace(q.Get("item")),
	}
	if posStr := firstNonEmpty("pos", "t", "time"); posStr != "" {
		if v, pErr := strconv.ParseFloat(posStr, 64); pErr == nil && v > 0 {
			act.StartSec = v
		}
	}
	if sStr := firstNonEmpty("season", "s"); sStr != "" {
		if v, pErr := strconv.Atoi(sStr); pErr == nil && v >= 0 {
			act.Season = v
			act.HasSeason = true
		}
	}
	if epStr := firstNonEmpty("episode", "ep", "e"); epStr != "" {
		if v, pErr := strconv.ParseFloat(epStr, 64); pErr == nil && v > 0 {
			act.Episode = v
		}
	}
	if tmdbStr := firstNonEmpty("tmdbId", "tmdbid", "tmdb"); tmdbStr != "" {
		if v, pErr := strconv.Atoi(tmdbStr); pErr == nil && v > 0 {
			act.TMDBID = v
		}
	}
	if bgmStr := firstNonEmpty("bangumiId", "bangumiid", "bgmId", "bgmid", "bgm"); bgmStr != "" {
		if v, pErr := strconv.Atoi(bgmStr); pErr == nil && v > 0 {
			act.BangumiID = v
		}
	}
	if mt := strings.ToLower(firstNonEmpty("type", "mediaType", "mediatype")); mt != "" {
		switch mt {
		case "movie", "film":
			act.MediaType = model.MediaMovie
		case "series", "tv", "show", "anime":
			act.MediaType = model.MediaSeries
		}
	}
	auto := strings.ToLower(strings.TrimSpace(q.Get("autoplay")))
	act.Autoplay = auto == "1" || auto == "true" || auto == "yes"

	switch host {
	case "play":
		if act.URL == "" {
			return nil, errors.New("anikino://play 缺少 url 参数")
		}
	case "open":
		if act.ItemID == "" && act.Source == "" && act.TMDBID == 0 && act.BangumiID == 0 {
			return nil, errors.New("anikino://open 缺少 source、item、tmdbId 或 bangumiId 参数")
		}
	case "search":
		act.Action = "search"
		act.Query = firstNonEmpty("q", "query", "keyword")
		if act.Query == "" && subPath != "" {
			if unesc, uErr := url.PathUnescape(subPath); uErr == nil {
				act.Query = strings.TrimSpace(unesc)
			}
		}
		if act.Query == "" {
			return nil, errors.New("anikino://search 缺少 q 参数")
		}
	case "go", "nav", "tab":
		act.Action = "go"
		target := subPath
		if target == "" {
			target = strings.ToLower(firstNonEmpty("target", "tab", "page"))
		}
		if idx := strings.IndexByte(target, '/'); idx >= 0 {
			target = target[:idx]
		}
		switch target {
		case "home", "library", "favorites", "history", "sources", "settings", "plugins", "downloads":
			act.Target = target
		default:
			return nil, fmt.Errorf("不支持的页面直达目标：%s", target)
		}
	case "plugin", "install-plugin":
		if host == "plugin" && subPath != "" && subPath != "install" {
			return nil, fmt.Errorf("不支持的插件操作：%s", subPath)
		}
		act.Action = "plugin_install"
		act.PluginID = firstNonEmpty("id", "pluginId", "plugin")
		act.PluginURL = firstNonEmpty("url", "link", "package")
		act.URL = "" // 清空直链播放字段避免歧义
		if act.PluginID == "" && act.PluginURL == "" {
			return nil, errors.New("anikino://plugin/install 缺少 id 或 url 参数")
		}
		if act.PluginURL != "" {
			pu, pErr := url.Parse(act.PluginURL)
			if pErr != nil || (pu.Scheme != "https" && pu.Scheme != "http") || pu.Host == "" {
				return nil, errors.New("插件下载链接仅支持有效的 http/https 地址")
			}
		}
	case "source", "add-source":
		if host == "source" && subPath != "" && subPath != "add" {
			return nil, fmt.Errorf("不支持的播放源操作：%s", subPath)
		}
		act.Action = "source_add"
		act.SourceID = firstNonEmpty("id", "sourceId", "source_id")
		if act.SourceID != "" {
			if len(act.SourceID) > 128 || strings.ContainsAny(act.SourceID, "\r\n\t/\\") {
				return nil, errors.New("anikino://source/add 的媒体源 ID 格式无效")
			}
		}
		act.SourceType = firstNonEmpty("type", "sourceType")
		// 兼容旧版 type=emby 的导入链接，新版使用品牌提示选择原生入口。
		if act.SourceType == "emby" && q.Get("native") == "anikino" {
			act.SourceType = "anikino"
		}
		act.SourceName = firstNonEmpty("name", "title")
		act.SourceURL = firstNonEmpty("url", "server", "host")
		act.Username = firstNonEmpty("username", "user")
		// 保留密码中的空格等字符。
		act.SourcePassword = q.Get("password")
		act.SourceAPIKey = firstNonEmpty("apiKey", "apikey", "api_key")
		act.SourceToken = firstNonEmpty("token", "X-Plex-Token", "x-plex-token")
		act.URL = "" // 避免误入直链播放
		if act.SourceID == "" && act.SourceType == "" && act.SourceURL == "" && act.SourceName == "" {
			return nil, errors.New("anikino://source/add 至少需要 id、type、name 或 url 参数")
		}
	case "control", "player":
		act.Action = "control"
		cmd := subPath
		if cmd == "" {
			cmd = strings.ToLower(firstNonEmpty("cmd", "command", "action"))
		}
		if idx := strings.IndexByte(cmd, '/'); idx >= 0 {
			cmd = cmd[:idx]
		}
		switch cmd {
		case "toggle", "play", "pause", "next", "prev", "seek", "mute", "volume", "stop":
			act.Command = cmd
		default:
			return nil, fmt.Errorf("不支持的播放控制指令：%s", cmd)
		}
		if valStr := firstNonEmpty("value", "v", "pos"); valStr != "" {
			if v, pErr := strconv.ParseFloat(valStr, 64); pErr == nil {
				act.Value = v
				act.HasValue = true
			}
		}
		if deltaStr := firstNonEmpty("delta", "offset", "by"); deltaStr != "" {
			if v, pErr := strconv.ParseFloat(deltaStr, 64); pErr == nil {
				act.Delta = v
				act.HasDelta = true
			}
		}
		if cmd == "seek" && !act.HasValue && !act.HasDelta {
			return nil, errors.New("anikino://control/seek 缺少 pos 或 delta 参数")
		}
		if cmd == "volume" && !act.HasValue && !act.HasDelta {
			return nil, errors.New("anikino://control/volume 缺少 value 或 delta 参数")
		}
	default:
		// 若省略 host 但携带了 url 参数，按 play 处理
		if act.URL != "" {
			act.Action = "play"
		} else {
			return nil, fmt.Errorf("未知的协议动作：%s", act.Action)
		}
	}
	return act, nil
}

// handleOpenFiles 处理系统右键「打开方式」或直接拖入窗口的视频、.strm、外挂字幕或 XML 弹幕文件。
func (a *App) handleOpenFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	videoExts := map[string]bool{
		".mkv": true, ".mp4": true, ".webm": true, ".mov": true,
		".avi": true, ".ts": true, ".m2ts": true, ".flv": true, ".m4v": true,
		".wmv": true, ".rmvb": true, ".mpg": true, ".mpeg": true, ".ogv": true, ".mk3d": true,
		".strm": true, ".iso": true,
	}
	var videoPath, subPath, xmlPath, akpkgPath string
	for _, p := range paths {
		clean := strings.TrimSpace(p)
		if clean == "" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(clean))
		switch {
		case ext == ".akpkg" && akpkgPath == "":
			akpkgPath = clean
		case videoExts[ext] && videoPath == "":
			videoPath = clean
		case ext == ".idx" && strings.EqualFold(filepath.Ext(subPath), ".sub") &&
			strings.TrimSuffix(clean, filepath.Ext(clean)) == strings.TrimSuffix(subPath, filepath.Ext(subPath)):
			subPath = clean
		case model.IsSubtitleExtension(ext) && subPath == "":
			subPath = clean
		case ext == ".xml" && xmlPath == "":
			xmlPath = clean
		}
	}

	if akpkgPath != "" && videoPath == "" {
		a.dispatchDeepLinkAction(&model.DeepLinkAction{
			Action:     "plugin_install",
			PluginPath: akpkgPath,
		})
		return
	}

	if videoPath != "" {
		target := videoPath
		if strings.EqualFold(filepath.Ext(target), ".strm") {
			if resolved, err := local.ResolveSTRMTarget(target); err == nil {
				target = resolved
			}
		} else if strings.EqualFold(filepath.Ext(target), ".iso") && a.stream != nil {
			target = a.stream.BlurayISOURL(target)
		}
		title := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
		q := url.Values{}
		q.Set("url", target)
		q.Set("title", title)
		if subPath != "" {
			q.Set("sub", subPath)
		}
		a.handleDeepLink("anikino://play?" + q.Encode())
		return
	}

	if subPath != "" && a.player.GetPlaybackState().Active {
		if err := a.player.LoadExternalSubtitle(subPath); err != nil {
			a.sendSystemNotification("playback", "subtitle", "无法加载字幕", "", err.Error())
		}
		return
	}

	if xmlPath != "" && a.player.GetPlaybackState().Active {
		req := a.beginDM()
		defer a.setDMStatus(req, "empty")
		if comments, err := danmaku.ParseXMLFile(xmlPath); err == nil && len(comments) > 0 {
			localMatch := model.DanmakuMatchInfo{
				SourceName:   "本地弹幕",
				EpisodeTitle: filepath.Base(xmlPath),
				MatchMode:    "local",
			}
			_ = a.applyDM(req, comments, xmlPath, "", "", 0, false, 0, localMatch)
		}
	}
}

// handleDeepLink 处理来自系统的 anikino:// 唤起请求，将主窗口前置并通知前端执行。
func (a *App) handleDeepLink(rawURL string) {
	act, err := ParseDeepLink(rawURL)
	if err != nil {
		// 解析错误可能包含带凭据的原始链接，不写入日志。
		log.Print("[AniKino] 忽略无效的协议唤起")
		return
	}
	log.Printf("[AniKino] 收到协议唤起：action=%s source=%s item=%s", act.Action, act.Source, act.ItemID)
	a.dispatchDeepLinkAction(act)
}

// dispatchDeepLinkAction 缓存并将协议或文件关联动作派发给主窗口前端。
func (a *App) dispatchDeepLinkAction(act *model.DeepLinkAction) {
	if act == nil {
		return
	}
	a.dlMu.Lock()
	a.pendingDeepLink = act
	a.dlMu.Unlock()

	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		w.Show()
		w.Focus()
		_ = deepLinkEvent.Emit(w, *act)
	}
}

// ConsumePendingDeepLink 消费并清空待处理的协议唤起请求（用于冷启动时前端挂载后主动拉取）。
func (a *App) ConsumePendingDeepLink() *model.DeepLinkAction {
	a.dlMu.Lock()
	defer a.dlMu.Unlock()
	act := a.pendingDeepLink
	a.pendingDeepLink = nil
	return act
}

// PlayDirectURL 通过当前选定的内核播放视频流 URL 或本地文件路径（供 anikino://play 协议使用）。
func (a *App) PlayDirectURL(rawURL, title, subURL string, startSec float64, presetID string) error {
	// 直链、文件打开和普通切集共用同一个取消序号。
	seq := a.player.BeginPlayback()
	defer a.player.EndTransition(seq)
	target := strings.TrimSpace(rawURL)
	if target == "" {
		return errors.New("播放地址不能为空")
	}
	cfg, err := a.store.GetSettings()
	if err != nil {
		cfg = model.DefaultSettings()
	}
	if presetID == "" {
		presetID = "original"
	}
	if strings.TrimSpace(title) == "" {
		if u, err := url.Parse(target); err == nil && u.Path != "" {
			title = filepath.Base(u.Path)
		} else {
			title = filepath.Base(target)
		}
		if title == "" || title == "." || title == "/" {
			title = "外部直链播放"
		}
	}
	var subs []model.SubtitleTrack
	if s := strings.TrimSpace(subURL); s != "" {
		subs = append(subs, model.SubtitleTrack{URL: s, Title: filepath.Base(s)})
	}

	formatHint := player.TargetFormatHint(target, "")
	target = a.resolvePlayTarget(target, formatHint, cfg, model.MediaSource{}, nil)
	subs = a.proxyPlaybackSubtitles(subs, cfg, model.MediaSource{})

	return a.player.Play(player.PlayRequest{
		Session:      seq,
		SourceType:   "direct",
		OnFirstFrame: a.emitPlaybackFirstFrame,
		OnStarted: func() {
			a.dmMu.Lock()
			a.dmRequest = danmakuRequest{token: a.player.PlaybackToken()}
			a.curDmSourceID, a.curDmItemID = "", ""
			a.curDmSeason, a.curDmEpisode, a.curDmEpIndex = 0, 0, -1
			a.curDmEpID = "direct"
			a.curDmXML = ""
			a.curDmComments = nil
			a.curDmAPIURL = ""
			a.curDmAPIKey = ""
			a.curDmAPIEp = 0
			a.curDmOffset = 0
			a.dmMu.Unlock()
			a.setNowPlayingMeta(title, "AniKino", "本地 / 直链播放", "", "", "", "", "", presetID)
		},
		Title:        title,
		SourceID:     "direct",
		ItemID:       "direct",
		EpisodeID:    "direct",
		TargetURL:    target,
		FormatHint:   formatHint,
		Subtitles:    subs,
		StartSec:     startSec,
		PresetID:     presetID,
		Settings:     cfg,
		WindowHandle: a.mainWindowHandle(),
		OnProgress: func(_, _ float64) {
			a.syncNowPlayingState(false)
		},
		OnFinished: func(_, _ float64, naturalEnd, _ bool) {
			if a.player.IsCurrent(seq) {
				a.clearNowPlaying()
				if naturalEnd {
					a.emitPlaybackEnded(seq)
				}
			}
		},
	})
}

// GetURLSchemeStatus 查询 anikino:// 自定义协议在当前系统的注册状态。
func (a *App) GetURLSchemeStatus() model.URLSchemeStatus {
	return model.URLSchemeStatus{
		Scheme:     "anikino",
		Registered: mygo.App.IsURLSchemeRegistered("anikino"),
	}
}

// RegisterURLScheme 手动重新将当前应用注册为 anikino:// 协议默认处理程序。
func (a *App) RegisterURLScheme() error {
	return mygo.App.RegisterURLScheme("anikino")
}
