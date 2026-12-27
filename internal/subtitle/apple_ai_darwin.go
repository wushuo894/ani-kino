//go:build darwin

package subtitle

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

const (
	appleHelperVersion    = "v1.0.0"
	appleHelperAssetName  = "anikino-apple-ai-darwin-universal"
	appleHelperReleaseURL = "https://github.com/wushuo894/anikino-apple-ai/releases/download/" + appleHelperVersion + "/" + appleHelperAssetName
	maxAppleHelperBytes   = 32 << 20 // 32 MiB 防御性上限
)

var (
	appleHelperMu  sync.Mutex
	appleHelperBin string
)

// findLocalAppleHelper 仅检查本地已就绪的桥接二进制（不触发网络下载）。
func findLocalAppleHelper(cacheDir string) string {
	appleHelperMu.Lock()
	defer appleHelperMu.Unlock()

	if appleHelperBin != "" {
		if info, err := os.Stat(appleHelperBin); err == nil && info.Size() > 0 {
			return appleHelperBin
		}
	}

	// 1. 优先复用主程序同目录预置的二进制（本地开发或自定义放置）
	if exe, err := os.Executable(); err == nil {
		bundled := filepath.Join(filepath.Dir(exe), "anikino-apple-ai")
		if info, sErr := os.Stat(bundled); sErr == nil && info.Size() > 0 {
			appleHelperBin = bundled
			return bundled
		}
	}

	if strings.TrimSpace(cacheDir) == "" {
		return ""
	}
	cached := filepath.Join(cacheDir, "bin", "anikino-apple-ai-"+appleHelperVersion)
	if info, err := os.Stat(cached); err == nil && info.Size() > 0 {
		appleHelperBin = cached
		return cached
	}
	return ""
}

// isValidMachO 校验下载到的文件是否为合法 macOS Mach-O / Universal Binary，避免误将代理 HTML 错误页当作可执行文件。
func isValidMachO(head []byte) bool {
	if len(head) < 4 {
		return false
	}
	magic := binary.BigEndian.Uint32(head[:4])
	switch magic {
	case 0xCAFEBABE, 0xBEBAFECA, // Universal Fat Binary
		0xFEEDFACF, 0xCFFAEDFE, // 64-bit Mach-O
		0xFEEDFACE, 0xCEFAEDFE: // 32-bit Mach-O
		return true
	default:
		return false
	}
}

// ensureAppleHelper 优先复用本地缓存，不存在时按精确版本 tag 从 GitHub Release 自动下载并缓存。
func ensureAppleHelper(ctx context.Context, cacheDir, proxyURL, downloadProxy string) (string, error) {
	if existing := findLocalAppleHelper(cacheDir); existing != "" {
		return existing, nil
	}

	appleHelperMu.Lock()
	defer appleHelperMu.Unlock()

	if strings.TrimSpace(cacheDir) == "" {
		cacheDir = os.TempDir()
	}
	binDir := filepath.Join(cacheDir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return "", err
	}
	binPath := filepath.Join(binDir, "anikino-apple-ai-"+appleHelperVersion)
	if info, err := os.Stat(binPath); err == nil && info.Size() > 0 {
		appleHelperBin = binPath
		return binPath, nil
	}

	effectiveProxy := strings.TrimSpace(downloadProxy)
	if effectiveProxy == "" {
		effectiveProxy = strings.TrimSpace(proxyURL)
	}
	dlCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	client := &http.Client{
		Transport: netproxy.SharedTransport(effectiveProxy, false),
		Timeout:   45 * time.Second,
	}
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, appleHelperReleaseURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载 macOS 端侧翻译组件失败（请检查网络或下载代理）：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 macOS 端侧翻译组件失败（HTTP %d，请确认 %s Release 已发布）", resp.StatusCode, appleHelperVersion)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAppleHelperBytes+1))
	if err != nil {
		return "", fmt.Errorf("读取 macOS 端侧翻译组件失败：%w", err)
	}
	if len(data) > maxAppleHelperBytes || !isValidMachO(data) {
		return "", errors.New("下载的 macOS 端侧翻译组件校验失败（非有效可执行文件）")
	}

	tmpPath := binPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o700); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, binPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	appleHelperBin = binPath
	return binPath, nil
}

// 仅缓存成功的检测，组件安装或更新后按文件信息重新探测。
var appleCapabilityCache struct {
	sync.Mutex
	info   os.FileInfo
	result model.AISubtitleCapability
}

// CheckAISubtitleCapability 检测当前 macOS 端侧翻译状态（不触发网络下载，避免阻塞设置页打开）。
func CheckAISubtitleCapability(cacheDir string) model.AISubtitleCapability {
	out := model.AISubtitleCapability{
		Platform:                "darwin",
		AppleSupported:          true,
		AppleTranslateSupported: true,
		AppleReason:             "首次使用时自动下载轻量组件（~200 KB），免 Key 离线可用",
		AppleTranslateHint:      "首次使用时自动下载轻量组件（~200 KB），免 Key 离线翻译且不限地区",
	}
	bin := findLocalAppleHelper(cacheDir)
	if bin == "" {
		return out
	}

	cache := &appleCapabilityCache
	cache.Lock()
	defer cache.Unlock()
	info, err := os.Stat(bin)
	if err != nil {
		return out
	}
	if cache.info != nil && os.SameFile(info, cache.info) && info.ModTime().Equal(cache.info.ModTime()) && info.Size() == cache.info.Size() {
		return cache.result
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, bin, "check").Output()
	if err != nil {
		return out
	}
	var res struct {
		Available          bool   `json:"available"`
		Reason             string `json:"reason"`
		TranslateSupported bool   `json:"translateSupported"`
		TranslateHint      string `json:"translateHint"`
	}
	if json.Unmarshal(bytes.TrimSpace(raw), &res) != nil {
		return out
	}
	out.AppleAvailable = res.Available
	out.AppleReason = res.Reason
	out.AppleTranslateSupported = res.TranslateSupported
	out.AppleTranslateHint = res.TranslateHint
	cache.info, cache.result = info, out
	return out
}

func translateWithAppleAI(ctx context.Context, cacheDir, proxyURL, downloadProxy, targetLang string, lines []string) ([]string, error) {
	bin, err := ensureAppleHelper(ctx, cacheDir, proxyURL, downloadProxy)
	if err != nil {
		return nil, err
	}
	sysPrompt, userPrompt := buildNumberedPrompt(targetLang, lines)
	reqBody, err := json.Marshal(map[string]string{
		"instructions": sysPrompt,
		"prompt":       userPrompt,
	})
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, bin, "translate")
	cmd.Stdin = bytes.NewReader(reqBody)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("Apple 端侧模型执行失败：%w %s", err, strings.TrimSpace(stderr.String()))
	}

	var res struct {
		Content string `json:"content"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &res); err != nil {
		return nil, fmt.Errorf("解析 Apple 端侧模型输出失败：%w", err)
	}
	if strings.TrimSpace(res.Error) != "" {
		return nil, errors.New(res.Error)
	}
	return parseNumberedResponse(res.Content, lines), nil
}

func translateWithAppleOffline(ctx context.Context, cacheDir, proxyURL, downloadProxy, targetLang string, lines []string) ([]string, error) {
	bin, err := ensureAppleHelper(ctx, cacheDir, proxyURL, downloadProxy)
	if err != nil {
		return nil, err
	}
	reqBody, err := json.Marshal(map[string]any{
		"targetLang": targetLang,
		"lines":      lines,
	})
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, bin, "translate-offline")
	cmd.Stdin = bytes.NewReader(reqBody)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("Apple 系统离线翻译执行失败：%w %s", err, strings.TrimSpace(stderr.String()))
	}

	var res struct {
		Lines []string `json:"lines"`
		Error string   `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &res); err != nil {
		return nil, fmt.Errorf("解析 Apple 离线翻译输出失败：%w", err)
	}
	if strings.TrimSpace(res.Error) != "" {
		return nil, errors.New(res.Error)
	}
	return res.Lines, nil
}
