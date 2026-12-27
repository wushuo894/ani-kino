package subtitle

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// TranslateConfig 描述 AI 字幕翻译运行参数。
type TranslateConfig struct {
	Provider      string // openai | apple_translate | apple
	BaseURL       string // OpenAI 兼容接口地址（如 https://api.deepseek.com/v1 或 http://127.0.0.1:11434/v1）
	APIKey        string // 可选（本机 Ollama / MLX 可留空）
	Model         string // 模型名称
	TargetLang    string // 目标语言（默认 简体中文）
	Bilingual     bool   // 是否输出双语对照（译文在上、原文在下）
	ProxyURL      string // 全局代理（对 localhost / 127.0.0.1 自动直连）
	DownloadProxy string // GitHub 下载代理（用于按需拉取 anikino-apple-ai Release）
	CacheDir      string // 字幕缓存目录（同时用于缓存 macOS 端侧桥接程序）
}

// BatchTranslator 是所有 AI 字幕翻译后端的统一接口（OpenAI 兼容 API / macOS Apple 端侧模型）。
type BatchTranslator interface {
	TranslateBatch(ctx context.Context, targetLang string, lines []string) ([]string, error)
}

var (
	reAssTag       = regexp.MustCompile(`\{[^}]*\}`)
	reAssLeading   = regexp.MustCompile(`^(\{[^}]*\})+`)
	reAssDrawing   = regexp.MustCompile(`\\p[1-9]`)
	reSRTTimeLine  = regexp.MustCompile(`^\d{1,2}:\d{2}:\d{2}[,.]\d{3}\s*-->\s*\d{1,2}:\d{2}:\d{2}[,.]\d{3}`)
	reVTTTimeLine  = regexp.MustCompile(`^(?:\d{1,2}:)?\d{2}:\d{2}\.\d{3}\s*-->\s*(?:\d{1,2}:)?\d{2}:\d{2}\.\d{3}`)
	reNumberedLine = regexp.MustCompile(`^\s*\[\[(\d+)\]\]\s*(.*)$`)
)

// NewBatchTranslator 按配置创建对应的翻译引擎。
func NewBatchTranslator(cfg TranslateConfig) (BatchTranslator, error) {
	prov := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if prov == "" {
		prov = "openai"
	}
	switch prov {
	case "apple":
		return &appleBatchTranslator{cacheDir: cfg.CacheDir, proxyURL: cfg.ProxyURL, downloadProxy: cfg.DownloadProxy}, nil
	case "apple_translate":
		return &appleOfflineTranslator{cacheDir: cfg.CacheDir, proxyURL: cfg.ProxyURL, downloadProxy: cfg.DownloadProxy}, nil
	case "openai":
		base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
		if base == "" {
			return nil, errors.New("请先在「设置 → 播放与字幕」中填写 OpenAI 兼容 API 地址")
		}
		modelName := strings.TrimSpace(cfg.Model)
		if modelName == "" {
			return nil, errors.New("请先在「设置 → 播放与字幕」中填写翻译模型名称")
		}
		return &openAIBatchTranslator{
			baseURL:  base,
			apiKey:   strings.TrimSpace(cfg.APIKey),
			model:    modelName,
			proxyURL: strings.TrimSpace(cfg.ProxyURL),
		}, nil
	default:
		return nil, fmt.Errorf("不支持的 AI 字幕引擎：%s", cfg.Provider)
	}
}

// TestTranslate 测试当前 AI 字幕配置是否可用，返回示例译文。
func TestTranslate(ctx context.Context, cfg TranslateConfig) (string, error) {
	tr, err := NewBatchTranslator(cfg)
	if err != nil {
		return "", err
	}
	target := strings.TrimSpace(cfg.TargetLang)
	if target == "" {
		target = "简体中文"
	}
	res, err := tr.TranslateBatch(ctx, target, []string{"こんにちは、世界！今夜の星空はとても綺麗ですね。"})
	if err != nil {
		return "", err
	}
	if len(res) == 0 || strings.TrimSpace(res[0]) == "" {
		return "", errors.New("模型未返回有效译文")
	}
	return strings.TrimSpace(res[0]), nil
}

// TranslateFile 读取本地或远程外挂字幕（.srt / .vtt / .ass / .ssa），调用 AI 翻译并写入缓存目录。
// 相同源文件与相同翻译参数会自动命中本地缓存，秒级返回。
func TranslateFile(
	ctx context.Context,
	srcPathOrURL string,
	cfg TranslateConfig,
	onProgress func(done, total int, stage string),
) (string, error) {
	src := strings.TrimSpace(srcPathOrURL)
	if src == "" {
		return "", errors.New("当前未选中外挂字幕，内封字幕暂不支持直接翻译")
	}
	targetLang := strings.TrimSpace(cfg.TargetLang)
	if targetLang == "" {
		targetLang = "简体中文"
	}
	if cfg.CacheDir == "" {
		return "", errors.New("缺少字幕缓存目录")
	}

	raw, ext, err := readSubtitleSource(ctx, src, cfg.ProxyURL)
	if err != nil {
		return "", err
	}
	extLower := strings.ToLower(ext)
	if extLower == "" {
		extLower = ".srt"
	}

	// 计算稳定缓存键（内容哈希 + 引擎 + 模型 + 目标语言 + 双语开关）
	h := sha1.New()
	h.Write(raw)
	_, _ = io.WriteString(h, "|"+strings.ToLower(cfg.Provider)+"|"+cfg.Model+"|"+targetLang+"|"+strconv.FormatBool(cfg.Bilingual))
	subCacheDir := filepath.Join(cfg.CacheDir, "subtitles")
	if err := os.MkdirAll(subCacheDir, 0o700); err != nil {
		return "", err
	}
	outPath := filepath.Join(subCacheDir, hex.EncodeToString(h.Sum(nil)[:8])+".ai"+extLower)
	if info, statErr := os.Stat(outPath); statErr == nil && info.Size() > 0 {
		if onProgress != nil {
			onProgress(1, 1, "已命中本地翻译缓存")
		}
		return outPath, nil
	}

	tr, err := NewBatchTranslator(cfg)
	if err != nil {
		return "", err
	}

	if onProgress != nil {
		onProgress(0, 1, "正在解析字幕时间轴...")
	}

	content := strings.TrimPrefix(string(raw), "\uFEFF")
	var translated string
	switch extLower {
	case ".ass", ".ssa":
		translated, err = translateASS(ctx, content, tr, cfg.Provider, targetLang, cfg.Bilingual, onProgress)
	default:
		translated, err = translateSRTorVTT(ctx, content, tr, cfg.Provider, targetLang, cfg.Bilingual, onProgress)
	}
	if err != nil {
		return "", err
	}

	tmp := outPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(translated), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return outPath, nil
}

func readSubtitleSource(ctx context.Context, src, proxyURL string) ([]byte, string, error) {
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		client := &http.Client{
			Transport: netproxy.SharedTransport(proxyURL, false),
			Timeout:   20 * time.Second,
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("User-Agent", model.UserAgent())
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", fmt.Errorf("下载外挂字幕失败：%w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, "", fmt.Errorf("下载外挂字幕失败（HTTP %d）", resp.StatusCode)
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteSubtitleBytes+1))
		if err != nil {
			return nil, "", fmt.Errorf("读取远程字幕失败：%w", err)
		}
		if len(raw) > maxRemoteSubtitleBytes {
			return nil, "", fmt.Errorf("远程字幕超过 %d MiB，已停止翻译", maxRemoteSubtitleBytes>>20)
		}
		return raw, filepath.Ext(strings.Split(src, "?")[0]), nil
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		return nil, "", fmt.Errorf("读取本地字幕失败：%w", err)
	}
	return raw, filepath.Ext(src), nil
}

// runBatches 将待翻译文本切片按批调度翻译，支持并发（OpenAI 3 路，Apple 端侧单路保稳定）。
func runBatches(
	ctx context.Context,
	texts []string,
	tr BatchTranslator,
	provider, targetLang string,
	onProgress func(done, total int, stage string),
) ([]string, error) {
	total := len(texts)
	if total == 0 {
		return []string{}, nil
	}
	batchSize := 20
	concurrency := 3
	if strings.EqualFold(provider, "apple") {
		// Apple 端侧 FoundationModels 上下文约 4K tokens，每批 14 句单路调度最稳定
		batchSize = 14
		concurrency = 1
	} else if strings.EqualFold(provider, "apple_translate") {
		// Apple 系统离线 Translation 框架原生批处理极快，单批 80 句即可秒翻整集
		batchSize = 80
		concurrency = 1
	}

	type batchJob struct {
		start int
		end   int
	}
	var jobs []batchJob
	for i := 0; i < total; i += batchSize {
		end := i + batchSize
		if end > total {
			end = total
		}
		jobs = append(jobs, batchJob{start: i, end: end})
	}

	out := make([]string, total)
	if onProgress != nil {
		onProgress(0, total, fmt.Sprintf("正在翻译字幕 (0/%d)...", total))
	}

	jobCh := make(chan batchJob, len(jobs))
	for _, j := range jobs {
		jobCh <- j
	}
	close(jobCh)

	batchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		doneCount atomic.Int32
		firstErr  error
		errOnce   sync.Once
		wg        sync.WaitGroup
	)

	workers := concurrency
	if workers > len(jobs) {
		workers = len(jobs)
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobCh {
				if batchCtx.Err() != nil {
					return
				}
				slice := texts[j.start:j.end]
				translated, err := tr.TranslateBatch(batchCtx, targetLang, slice)
				if err != nil {
					errOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
				for idx := 0; idx < len(slice); idx++ {
					if idx < len(translated) && strings.TrimSpace(translated[idx]) != "" {
						out[j.start+idx] = strings.TrimSpace(translated[idx])
					} else {
						out[j.start+idx] = slice[idx]
					}
				}
				cur := int(doneCount.Add(int32(len(slice))))
				if onProgress != nil {
					onProgress(cur, total, fmt.Sprintf("正在翻译字幕 (%d/%d)...", cur, total))
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// translateSRTorVTT 无损解析并重建 .srt / .vtt 字幕，完整保留时间戳与序号。
func translateSRTorVTT(
	ctx context.Context,
	content string,
	tr BatchTranslator,
	provider, targetLang string,
	bilingual bool,
	onProgress func(done, total int, stage string),
) (string, error) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	type blockRef struct {
		startLine int
		endLine   int
		origText  string
	}
	var refs []blockRef
	var plainTexts []string

	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !reSRTTimeLine.MatchString(line) && !reVTTTimeLine.MatchString(line) {
			continue
		}
		start := i + 1
		end := start
		for end < len(lines) && strings.TrimSpace(lines[end]) != "" {
			end++
		}
		if end > start {
			orig := strings.TrimSpace(strings.Join(lines[start:end], "\n"))
			if orig != "" {
				refs = append(refs, blockRef{startLine: start, endLine: end, origText: orig})
				plainTexts = append(plainTexts, strings.ReplaceAll(orig, "\n", " "))
			}
		}
		i = end
	}

	if len(refs) == 0 {
		return content, nil
	}

	translated, err := runBatches(ctx, plainTexts, tr, provider, targetLang, onProgress)
	if err != nil {
		return "", err
	}

	// 从后向前替换，避免行号偏移
	for idx := len(refs) - 1; idx >= 0; idx-- {
		r := refs[idx]
		t := translated[idx]
		var replacement []string
		if bilingual && !strings.EqualFold(strings.TrimSpace(t), strings.TrimSpace(r.origText)) {
			replacement = []string{t, r.origText}
		} else {
			replacement = []string{t}
		}
		newLines := make([]string, 0, len(lines)-(r.endLine-r.startLine)+len(replacement))
		newLines = append(newLines, lines[:r.startLine]...)
		newLines = append(newLines, replacement...)
		newLines = append(newLines, lines[r.endLine:]...)
		lines = newLines
	}
	return strings.Join(lines, "\n"), nil
}

// translateASS 无损解析并重建 .ass / .ssa 字幕，保留样式表、特效定位前缀并跳过矢量绘图行。
func translateASS(
	ctx context.Context,
	content string,
	tr BatchTranslator,
	provider, targetLang string,
	bilingual bool,
	onProgress func(done, total int, stage string),
) (string, error) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	type assRef struct {
		lineIdx       int
		prefix        string // "Dialogue: ...," 前 9 列
		leadingTags   string // 句首保留的定位/特效标签（如 {\an8\pos(x,y)}）
		origRawText   string
		origPlainText string
	}
	var refs []assRef
	var plainTexts []string

	inEvents := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inEvents = strings.EqualFold(trimmed, "[Events]")
			continue
		}
		if !inEvents || !strings.HasPrefix(trimmed, "Dialogue:") {
			continue
		}
		// ASS Dialogue 标准格式为 9 个逗号分隔前置字段 + 第 10 字段 Text
		commaCount := 0
		textStart := -1
		for pos := 0; pos < len(line); pos++ {
			if line[pos] == ',' {
				commaCount++
				if commaCount == 9 {
					textStart = pos + 1
					break
				}
			}
		}
		if textStart < 0 || textStart >= len(line) {
			continue
		}
		rawText := line[textStart:]
		if reAssDrawing.MatchString(rawText) {
			continue
		}
		leading := reAssLeading.FindString(rawText)
		plain := reAssTag.ReplaceAllString(rawText, "")
		plain = strings.ReplaceAll(plain, `\N`, " ")
		plain = strings.ReplaceAll(plain, `\n`, " ")
		plain = strings.TrimSpace(plain)
		if plain == "" {
			continue
		}
		refs = append(refs, assRef{
			lineIdx:       i,
			prefix:        line[:textStart],
			leadingTags:   leading,
			origRawText:   rawText,
			origPlainText: plain,
		})
		plainTexts = append(plainTexts, plain)
	}

	if len(refs) == 0 {
		return content, nil
	}

	translated, err := runBatches(ctx, plainTexts, tr, provider, targetLang, onProgress)
	if err != nil {
		return "", err
	}

	for idx, r := range refs {
		t := strings.ReplaceAll(translated[idx], "\n", `\N`)
		if bilingual && !strings.EqualFold(strings.TrimSpace(t), strings.TrimSpace(r.origPlainText)) {
			lines[r.lineIdx] = r.prefix + r.leadingTags + t + `\N{\r\fs14\c&HCCCCCC&}` + r.origPlainText
		} else {
			lines[r.lineIdx] = r.prefix + r.leadingTags + t
		}
	}
	return strings.Join(lines, "\n"), nil
}

// buildNumberedPrompt 构造严格编号行翻译提示词，确保批量翻译 1:1 行号对齐。
func buildNumberedPrompt(targetLang string, lines []string) (sysPrompt, userPrompt string) {
	sysPrompt = fmt.Sprintf(
		"你是一名资深动漫与影视字幕翻译专家。请将用户提供的带编号台词精准、自然、口语化地翻译为%s。"+
			"严格要求：必须逐行保留 [[编号]] 前缀，每行只输出对应的译文，不要合并或拆分行，不要输出任何额外解释或 Markdown 代码块。",
		targetLang,
	)
	var b strings.Builder
	for i, line := range lines {
		clean := strings.ReplaceAll(strings.TrimSpace(line), "\n", " ")
		fmt.Fprintf(&b, "[[%d]] %s\n", i, clean)
	}
	return sysPrompt, b.String()
}

// parseNumberedResponse 解析模型返回的 [[i]] 译文行，缺失行自动回退原文防止错位。
func parseNumberedResponse(raw string, orig []string) []string {
	out := make([]string, len(orig))
	copy(out, orig)

	matched := 0
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		m := reNumberedLine.FindStringSubmatch(line)
		if len(m) != 3 {
			continue
		}
		idx, err := strconv.Atoi(m[1])
		if err != nil || idx < 0 || idx >= len(orig) {
			continue
		}
		text := strings.TrimSpace(m[2])
		if text != "" {
			out[idx] = text
			matched++
		}
	}

	// 兜底：若模型完全没按 [[i]] 编号输出但非空行数与输入一致，按行序对齐
	if matched == 0 {
		var nonEmpty []string
		for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
			s := strings.TrimSpace(line)
			if s != "" && !strings.HasPrefix(s, "```") {
				nonEmpty = append(nonEmpty, s)
			}
		}
		if len(nonEmpty) == len(orig) {
			return nonEmpty
		}
	}
	return out
}

type openAIBatchTranslator struct {
	baseURL  string
	apiKey   string
	model    string
	proxyURL string
}

func isLocalEndpoint(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func resolveOpenAIEndpoint(rawBase, suffix string) string {
	base := strings.TrimRight(strings.TrimSpace(rawBase), "/")
	if base == "" {
		return ""
	}
	if strings.HasSuffix(base, suffix) {
		return base
	}
	if u, err := url.Parse(base); err == nil {
		p := strings.TrimRight(u.Path, "/")
		if p == "" {
			return base + "/v1" + suffix
		}
		if strings.HasSuffix(p, "/chat/completions") && suffix != "/chat/completions" {
			return strings.TrimSuffix(base, "/chat/completions") + suffix
		}
	}
	return base + suffix
}

// ListOpenAIModels 从 OpenAI 官方或任意兼容中转站（OneAPI / NewAPI / OpenRouter / Ollama 等）拉取可用模型列表。
func ListOpenAIModels(ctx context.Context, baseURL, apiKey, proxyURL string) ([]string, error) {
	endpoint := resolveOpenAIEndpoint(baseURL, "/models")
	if endpoint == "" {
		return nil, errors.New("请先填写 API 地址或中转站域名")
	}
	proxy := strings.TrimSpace(proxyURL)
	if isLocalEndpoint(endpoint) {
		proxy = ""
	}
	client := &http.Client{
		Transport: netproxy.SharedTransport(proxy, false),
		Timeout:   20 * time.Second,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	if key := strings.TrimSpace(apiKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("拉取模型列表失败：%w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("拉取模型列表返回 HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("解析模型列表失败：%w", err)
	}
	seen := make(map[string]struct{}, len(payload.Data))
	out := make([]string, 0, len(payload.Data))
	for _, m := range payload.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

func (o *openAIBatchTranslator) TranslateBatch(ctx context.Context, targetLang string, lines []string) ([]string, error) {
	sysPrompt, userPrompt := buildNumberedPrompt(targetLang, lines)

	endpoint := resolveOpenAIEndpoint(o.baseURL, "/chat/completions")

	payload := map[string]any{
		"model":       o.model,
		"temperature": 0.3,
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": userPrompt},
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	proxy := o.proxyURL
	if isLocalEndpoint(endpoint) {
		proxy = ""
	}
	client := &http.Client{
		Transport: netproxy.SharedTransport(proxy, false),
		Timeout:   90 * time.Second,
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	if o.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("AI 翻译接口请求失败：%w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBytes))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return nil, fmt.Errorf("AI 翻译接口返回 HTTP %d：%s", resp.StatusCode, msg)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("解析 AI 翻译响应失败：%w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, errors.New(parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return nil, errors.New("AI 模型未返回任何译文内容")
	}
	return parseNumberedResponse(parsed.Choices[0].Message.Content, lines), nil
}

type appleBatchTranslator struct {
	cacheDir      string
	proxyURL      string
	downloadProxy string
}

func (a *appleBatchTranslator) TranslateBatch(ctx context.Context, targetLang string, lines []string) ([]string, error) {
	return translateWithAppleAI(ctx, a.cacheDir, a.proxyURL, a.downloadProxy, targetLang, lines)
}

type appleOfflineTranslator struct {
	cacheDir      string
	proxyURL      string
	downloadProxy string
}

func (a *appleOfflineTranslator) TranslateBatch(ctx context.Context, targetLang string, lines []string) ([]string, error) {
	return translateWithAppleOffline(ctx, a.cacheDir, a.proxyURL, a.downloadProxy, targetLang, lines)
}
