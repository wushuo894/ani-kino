package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/subtitle"
)

// PlayerConvertSubtitleToSC 将当前激活的外挂繁体字幕实时转换为简体字幕并热挂载。
func (a *App) PlayerConvertSubtitleToSC() (string, error) {
	subPath := a.player.CurrentSubtitleFile()
	if subPath == "" {
		return "", errors.New("请先选中一条外挂字幕轨（内封字幕不支持直接转换）")
	}
	outPath, err := subtitle.ConvertFileToSimplified(subPath, filepath.Join(a.paths.CacheDir, "subtitles"))
	if err != nil {
		return "", err
	}
	if err := a.player.LoadExternalSubtitle(outPath); err != nil {
		return "", err
	}
	return filepath.Base(outPath), nil
}

// CheckAISubtitleCapability 检测当前设备对 macOS 系统端侧模型（Apple FoundationModels）的可用状态。
func (a *App) CheckAISubtitleCapability() model.AISubtitleCapability {
	return subtitle.CheckAISubtitleCapability(a.paths.CacheDir)
}

// ListAISubtitleModels 从 OpenAI 官方或自定义中转站拉取可用模型列表，供设置页一键选择。
func (a *App) ListAISubtitleModels(baseURL, apiKey string) ([]string, error) {
	cfg, _ := a.store.GetSettings()
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return subtitle.ListOpenAIModels(ctx, baseURL, apiKey, proxyURL)
}

// TestAISubtitleConfig 使用指定参数（支持测试尚未保存的表单值）试译一句日语台词，验证 AI 字幕配置是否可用。
func (a *App) TestAISubtitleConfig(provider, baseURL, apiKey, modelName, targetLang string) (string, error) {
	cfg, _ := a.store.GetSettings()
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return subtitle.TestTranslate(ctx, subtitle.TranslateConfig{
		Provider:      strings.TrimSpace(provider),
		BaseURL:       strings.TrimSpace(baseURL),
		APIKey:        strings.TrimSpace(apiKey),
		Model:         strings.TrimSpace(modelName),
		TargetLang:    strings.TrimSpace(targetLang),
		ProxyURL:      proxyURL,
		DownloadProxy: netproxy.EffectiveDownloadProxy(cfg),
		CacheDir:      a.paths.CacheDir,
	})
}

// PlayerGetAITranslateProgress 查询当前播放器 AI 字幕翻译的实时进度。
func (a *App) PlayerGetAITranslateProgress() model.AISubtitleTranslateProgress {
	a.aiSubMu.RLock()
	defer a.aiSubMu.RUnlock()
	return a.aiSubProg
}

// PlayerTranslateSubtitleAI 使用配置的 AI 翻译引擎（OpenAI 兼容 API 或 macOS 端侧模型）翻译当前外挂字幕并热挂载。
func (a *App) PlayerTranslateSubtitleAI() (string, error) {
	subPath := a.player.CurrentSubtitleFile()
	if subPath == "" {
		return "", errors.New("请先选中一条外挂字幕轨（内封字幕暂不支持直接 AI 翻译）")
	}

	a.aiSubMu.Lock()
	if a.aiSubProg.Running {
		a.aiSubMu.Unlock()
		return "", errors.New("已有字幕正在 AI 翻译中，请稍候")
	}
	a.aiSubProg = model.AISubtitleTranslateProgress{
		Running: true,
		Stage:   "正在准备 AI 翻译...",
	}
	a.aiSubMu.Unlock()

	defer func() {
		a.aiSubMu.Lock()
		a.aiSubProg.Running = false
		a.aiSubMu.Unlock()
	}()

	cfg, err := a.store.GetSettings()
	if err != nil {
		return "", err
	}
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	outPath, err := subtitle.TranslateFile(ctx, subPath, subtitle.TranslateConfig{
		Provider:      cfg.AISubProvider,
		BaseURL:       cfg.AISubBaseURL,
		APIKey:        cfg.AISubAPIKey,
		Model:         cfg.AISubModel,
		TargetLang:    cfg.AISubTargetLang,
		Bilingual:     cfg.AISubBilingual,
		ProxyURL:      proxyURL,
		DownloadProxy: netproxy.EffectiveDownloadProxy(cfg),
		CacheDir:      a.paths.CacheDir,
	}, func(done, total int, stage string) {
		pct := 0
		if total > 0 {
			pct = done * 100 / total
			if pct > 100 {
				pct = 100
			}
		}
		a.aiSubMu.Lock()
		a.aiSubProg = model.AISubtitleTranslateProgress{
			Running: true,
			Done:    done,
			Total:   total,
			Percent: pct,
			Stage:   stage,
		}
		a.aiSubMu.Unlock()
	})
	if err != nil {
		a.aiSubMu.Lock()
		a.aiSubProg.Error = err.Error()
		a.aiSubMu.Unlock()
		return "", err
	}

	if err := a.player.LoadExternalSubtitle(outPath); err != nil {
		return "", err
	}
	a.aiSubMu.Lock()
	a.aiSubProg = model.AISubtitleTranslateProgress{
		Running: false,
		Done:    1,
		Total:   1,
		Percent: 100,
		Stage:   "翻译完成并已加载",
	}
	a.aiSubMu.Unlock()
	return filepath.Base(outPath), nil
}

func (a *App) allOnlineSubtitleProviders() []subtitle.OnlineProvider {
	list := []subtitle.OnlineProvider{subtitle.NewXunleiProvider()}
	if a.plugins != nil {
		for _, p := range a.plugins.ListEnabledSubtitleProviders() {
			list = append(list, p)
		}
	}
	return list
}

// ListOnlineSubtitleProviders 返回内置迅雷字幕与所有已启用的在线字幕插件列表。
func (a *App) ListOnlineSubtitleProviders() []model.PluginSubtitleMeta {
	out := []model.PluginSubtitleMeta{
		{
			ID:          "xunlei",
			Name:        "迅雷字幕（内置）",
			Description: "免 API Key、国内直连，覆盖热门电影、美剧与番剧中文字幕",
			Builtin:     true,
		},
	}
	if a.plugins != nil {
		out = append(out, a.plugins.ListEnabledSubtitleMetas()...)
	}
	return out
}

// subtitleSearch 统一控制一次搜索内两批关键词及所有字幕源的生命周期。
type subtitleSearch struct {
	once               sync.Once
	language, proxyURL string
	providers          []subtitle.OnlineProvider
	ctx                context.Context
	cancel             context.CancelFunc
}

// BeginSubtitleSearch 创建有时限的搜索会话，页面异常退出也能自动释放。
func (a *App) BeginSubtitleSearch() string {
	id := newID()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	a.subtitleSearches.Store(id, &subtitleSearch{ctx: ctx, cancel: cancel})
	context.AfterFunc(ctx, func() { a.subtitleSearches.Delete(id) })
	return id
}

// CancelSubtitleSearch 仅中止指定会话，旧弹窗的清理不会打断下一次搜索。
func (a *App) CancelSubtitleSearch(id string) {
	if value, ok := a.subtitleSearches.LoadAndDelete(id); ok {
		value.(*subtitleSearch).cancel()
	}
}

// SearchSubtitleTerm 查询单个关键词，已取消的会话不允许启动新请求。
func (a *App) SearchSubtitleTerm(id, providerID, query string, season int, episode float64, tmdbID int, mediaType string) ([]model.OnlineSubtitleItem, error) {
	value, ok := a.subtitleSearches.Load(id)
	if !ok {
		return nil, context.Canceled
	}
	session := value.(*subtitleSearch)
	parent := session.ctx
	if err := parent.Err(); err != nil {
		return nil, err
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []model.OnlineSubtitleItem{}, nil
	}
	// 同一会话首个有效请求创建快照，并发关键词共享配置和来源列表。
	session.once.Do(func() {
		cfg, _ := a.store.GetSettings()
		session.language = cfg.TMDBLanguage
		if cfg.ProxyEnabled {
			session.proxyURL = strings.TrimSpace(cfg.ProxyURL)
		}
		session.providers = a.allOnlineSubtitleProviders()
	})
	req := subtitle.OnlineSearchRequest{
		Query:     q,
		Season:    season,
		Episode:   episode,
		TMDBID:    tmdbID,
		MediaType: mediaType,
		Language:  session.language,
		ProxyURL:  session.proxyURL,
	}

	providers := session.providers
	pid := strings.TrimSpace(providerID)
	if pid != "" {
		for _, p := range providers {
			if p.ID() == pid {
				ctx, cancel := context.WithTimeout(parent, 20*time.Second)
				defer cancel()
				return p.Search(ctx, req)
			}
		}
		return nil, errors.New("指定的在线字幕源不可用或未启用")
	}

	// 聚合搜索：并发查询所有已启用字幕源，单源失败不影响其他源返回
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()

	results := make([][]model.OnlineSubtitleItem, len(providers))
	errs := make([]error, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Add(1)
		go func(idx int, prov subtitle.OnlineProvider) {
			defer wg.Done()
			items, err := prov.Search(ctx, req)
			results[idx] = items
			errs[idx] = err
		}(i, p)
	}
	wg.Wait()

	merged := make([]model.OnlineSubtitleItem, 0, 32)
	var firstErr error
	for i := range results {
		if errs[i] != nil && firstErr == nil {
			firstErr = errs[i]
		}
		merged = append(merged, results[i]...)
	}
	if len(merged) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return merged, nil
}

// PlayerDownloadAndLoadSubtitle 下载（并自动解压 ZIP）选中的在线字幕文件，立即热挂载到当前播放器。
func (a *App) PlayerDownloadAndLoadSubtitle(item model.OnlineSubtitleItem) (string, error) {
	cfg, _ := a.store.GetSettings()
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dlURL := strings.TrimSpace(item.DownloadURL)
	headers := item.Headers
	if dlURL == "" {
		var prov subtitle.OnlineProvider
		for _, p := range a.allOnlineSubtitleProviders() {
			if p.ID() == item.ProviderID {
				prov = p
				break
			}
		}
		if prov == nil {
			return "", errors.New("未找到对应的在线字幕源")
		}
		var err error
		dlURL, headers, err = prov.ResolveDownload(ctx, item, proxyURL)
		if err != nil {
			return "", err
		}
	}

	a.dmMu.Lock()
	dlHint := subtitle.OnlineDownloadHint{
		Season:  a.curDmSeason,
		Episode: a.curDmEpisode,
	}
	a.dmMu.Unlock()

	outPath, err := subtitle.DownloadOnlineSubtitle(ctx, dlURL, headers, item.Format, a.paths.CacheDir, proxyURL, dlHint)
	if err != nil {
		return "", err
	}
	if err := a.player.LoadExternalSubtitle(outPath); err != nil {
		return "", err
	}
	return filepath.Base(outPath), nil
}
