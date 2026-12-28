package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/subtitle"
)

// SubtitleAdapter 将 type=="subtitle" 的 JS 插件适配为标准 subtitle.OnlineProvider。
// 采用懒加载策略：启动不创建 goja VM，仅在用户主动触发在线搜索字幕时初始化。
type SubtitleAdapter struct {
	manifest  model.PluginManifest
	pluginDir string
	getConfig func() map[string]string

	rtMu    sync.Mutex
	runtime *Runtime
}

// NewSubtitleAdapter 创建懒加载在线字幕插件适配器。
func NewSubtitleAdapter(manifest model.PluginManifest, pluginDir string, getConfig func() map[string]string) *SubtitleAdapter {
	return &SubtitleAdapter{
		manifest:  manifest,
		pluginDir: pluginDir,
		getConfig: getConfig,
	}
}

func (a *SubtitleAdapter) ID() string   { return a.manifest.ID }
func (a *SubtitleAdapter) Name() string { return a.manifest.Name }

func (a *SubtitleAdapter) ensureRuntime() (*Runtime, error) {
	a.rtMu.Lock()
	defer a.rtMu.Unlock()
	if a.runtime != nil {
		return a.runtime, nil
	}
	rt, err := NewRuntime(a.manifest, a.pluginDir, nil)
	if err != nil {
		return nil, err
	}
	a.runtime = rt
	return rt, nil
}

func (a *SubtitleAdapter) currentConfig() map[string]string {
	if a.getConfig != nil {
		return a.getConfig()
	}
	return map[string]string{}
}

func (a *SubtitleAdapter) Search(ctx context.Context, req subtitle.OnlineSearchRequest) ([]model.OnlineSubtitleItem, error) {
	rt, err := a.ensureRuntime()
	if err != nil {
		return nil, err
	}
	if !rt.HasFunction("search") {
		return nil, errors.New("字幕插件未实现 search 方法")
	}
	payload := map[string]any{
		"query":     strings.TrimSpace(req.Query),
		"season":    req.Season,
		"episode":   req.Episode,
		"tmdbId":    req.TMDBID,
		"mediaType": req.MediaType,
		"language":  req.Language,
		"proxyUrl":  "", // 兼容旧插件请求字段。网络请求遵循宿主代理规则。
		"config":    a.currentConfig(),
	}
	// 显式接收多种时间格式，避免字符串时间导致整个插件结果反序列化失败。
	var raw []json.RawMessage
	if err := rt.Call(ctx, "search", &raw, payload); err != nil {
		return nil, err
	}
	out := make([]model.OnlineSubtitleItem, 0, len(raw))
	for i, data := range raw {
		var row struct {
			model.OnlineSubtitleItem
			FileSize    any             `json:"fileSize"`
			Size        any             `json:"size"`
			FileBytes   any             `json:"file_size"`
			Resolution  any             `json:"resolution"`
			PublishedAt json.RawMessage `json:"publishedAt"`
		}
		// 先解析常规字段，再单独用兼容类型读取所有时间别名。
		if err := json.Unmarshal(data, &row); err != nil {
			return nil, err
		}
		var times subtitle.ResultTimes
		if err := json.Unmarshal(data, &times); err != nil {
			return nil, err
		}
		it := row.OnlineSubtitleItem
		// 兼容插件以字符串返回文件字节数、以数字返回视频高度。
		it.FileSize = subtitle.ResultCount(row.FileSize, row.FileBytes, row.Size)
		if resolution, ok := row.Resolution.(string); ok {
			it.Resolution = strings.TrimSpace(resolution)
		} else if height := subtitle.ResultCount(row.Resolution); height > 0 {
			it.Resolution = fmt.Sprintf("%dp", height)
		}
		it.PublishedAt = times.UnixMillis()
		if strings.TrimSpace(it.Title) == "" && strings.TrimSpace(it.DownloadURL) == "" {
			continue
		}
		it.ProviderID = a.manifest.ID
		it.ProviderName = a.manifest.Name
		if strings.TrimSpace(it.ID) == "" {
			it.ID = fmt.Sprintf("%s-%d", a.manifest.ID, i)
		}
		out = append(out, it)
	}
	return out, nil
}

// ResolveDownload 返回现有下载地址，或调用插件解析地址与下载鉴权头。
func (a *SubtitleAdapter) ResolveDownload(ctx context.Context, item model.OnlineSubtitleItem) (string, map[string]string, error) {
	if strings.TrimSpace(item.DownloadURL) != "" {
		return item.DownloadURL, item.Headers, nil
	}
	rt, err := a.ensureRuntime()
	if err != nil {
		return "", nil, err
	}
	if !rt.HasFunction("resolveDownload") {
		return "", nil, errors.New("该字幕缺少下载链接且插件未实现 resolveDownload")
	}
	payload := map[string]any{
		"id":       item.ID,
		"title":    item.Title,
		"proxyUrl": "", // 兼容旧插件请求字段。
		"config":   a.currentConfig(),
	}
	var res struct {
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers,omitempty"`
	}
	if err := rt.Call(ctx, "resolveDownload", &res, payload); err != nil {
		return "", nil, err
	}
	if strings.TrimSpace(res.URL) == "" {
		return "", nil, errors.New("未能解析到有效字幕下载链接")
	}
	return strings.TrimSpace(res.URL), res.Headers, nil
}
