package subtitle

import (
	"archive/zip"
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
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

const maxOnlineSubtitleBytes = 16 << 20 // 单次在线字幕/压缩包下载上限 16 MiB

// OnlineSearchRequest 描述在线字幕搜索的上下文参数。
type OnlineSearchRequest struct {
	Query     string
	Season    int
	Episode   float64
	TMDBID    int
	MediaType string
	Language  string
	ProxyURL  string
}

// OnlineProvider 是所有在线字幕源（内置迅雷与 type=="subtitle" 插件）的统一抽象接口。
type OnlineProvider interface {
	ID() string
	Name() string
	Search(ctx context.Context, req OnlineSearchRequest) ([]model.OnlineSubtitleItem, error)
	ResolveDownload(ctx context.Context, item model.OnlineSubtitleItem, proxyURL string) (string, map[string]string, error)
}

// ResultCount 兼容字幕源返回的整数和十进制字符串，忽略未知值和带单位的模糊数字。
func ResultCount(values ...any) int64 {
	for _, raw := range values {
		switch v := raw.(type) {
		case float64:
			if n := int64(v); n > 0 && float64(n) == v {
				return n
			}
		case string:
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

// XunleiProvider 是内置免 Key、国内直连的迅雷在线字幕源。
type XunleiProvider struct {
	apiBase string // 留空使用官方地址，供单测注入 mock server
}

// NewXunleiProvider 创建内置迅雷在线字幕源。
func NewXunleiProvider() *XunleiProvider {
	return &XunleiProvider{}
}

func (x *XunleiProvider) ID() string   { return "xunlei" }
func (x *XunleiProvider) Name() string { return "迅雷字幕（内置）" }

func (x *XunleiProvider) Search(ctx context.Context, req OnlineSearchRequest) ([]model.OnlineSubtitleItem, error) {
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return []model.OnlineSubtitleItem{}, nil
	}
	base := strings.TrimRight(strings.TrimSpace(x.apiBase), "/")
	if base == "" {
		base = "https://api-shoulei-ssl.xunlei.com"
	}
	endpoint := base + "/oracle/subtitle?name=" + url.QueryEscape(q)

	client := &http.Client{
		Transport: netproxy.SharedTransport(req.ProxyURL, false),
		Timeout:   15 * time.Second,
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("User-Agent", model.UserAgent())

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("迅雷字幕检索失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("迅雷字幕返回 HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Code int `json:"code"`
		Data []struct {
			ResultTimes
			Size          any      `json:"size"`
			FileSize      any      `json:"file_size"`
			FileBytes     any      `json:"fileSize"`
			Downloads     any      `json:"downloads"`
			DownloadCount any      `json:"download_count"`
			GroupName     string   `json:"group_name"`
			GCID          string   `json:"gcid"`
			CID           string   `json:"cid"`
			URL           string   `json:"url"`
			Ext           string   `json:"ext"`
			Name          string   `json:"name"`
			Languages     []string `json:"languages"`
			Score         float64  `json:"score"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("解析迅雷字幕响应失败：%w", err)
	}

	out := make([]model.OnlineSubtitleItem, 0, len(payload.Data))
	seen := make(map[string]struct{}, len(payload.Data))
	for i, d := range payload.Data {
		dl := strings.TrimSpace(d.URL)
		if dl == "" || (!strings.HasPrefix(dl, "http://") && !strings.HasPrefix(dl, "https://")) {
			continue
		}
		if _, dup := seen[dl]; dup {
			continue
		}
		seen[dl] = struct{}{}

		ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d.Ext), "."))
		if ext == "" {
			ext = inferSubExtFromURL(dl)
		}
		title := strings.TrimSpace(d.Name)
		if title == "" {
			// 不用搜索词伪造文件名，避免无名称的结果误进置顶组。
			title = "未命名字幕." + ext
		}
		lang := strings.Join(d.Languages, " / ")
		id := strings.TrimSpace(d.GCID)
		if id == "" {
			id = fmt.Sprintf("xl-%d", i)
		}
		out = append(out, model.OnlineSubtitleItem{
			FileSize:     ResultCount(d.FileSize, d.FileBytes, d.Size),
			Downloads:    int(ResultCount(d.Downloads, d.DownloadCount)),
			GroupName:    strings.TrimSpace(d.GroupName),
			PublishedAt:  d.UnixMillis(),
			ProviderID:   x.ID(),
			ProviderName: x.Name(),
			ID:           id,
			Title:        title,
			Language:     lang,
			Format:       ext,
			DownloadURL:  dl,
			Score:        d.Score,
		})
	}
	// 由搜索列表跨源统一排序后再截取，避免靠后的精确匹配被提前丢弃。
	return out, nil
}

func (x *XunleiProvider) ResolveDownload(_ context.Context, item model.OnlineSubtitleItem, _ string) (string, map[string]string, error) {
	if strings.TrimSpace(item.DownloadURL) == "" {
		return "", nil, errors.New("该字幕缺少下载链接")
	}
	return item.DownloadURL, item.Headers, nil
}

func inferSubExtFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "srt"
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(u.Path), "."))
	switch ext {
	case "ass", "ssa", "srt", "vtt", "zip":
		return ext
	default:
		return "srt"
	}
}

// DownloadOnlineSubtitle 下载在线字幕（自动识别并解压 .zip 压缩包中的最佳中文字幕），落盘到缓存目录供 libmpv 热挂载。
func DownloadOnlineSubtitle(
	ctx context.Context,
	downloadURL string,
	headers map[string]string,
	formatHint string,
	cacheDir string,
	proxyURL string,
) (string, error) {
	rawURL := strings.TrimSpace(downloadURL)
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return "", errors.New("无效的字幕下载地址")
	}
	if cacheDir == "" {
		return "", errors.New("缺少字幕缓存目录")
	}

	client := &http.Client{
		Transport: netproxy.SharedTransport(proxyURL, false),
		Timeout:   25 * time.Second,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		key := strings.TrimSpace(k)
		if key == "" || strings.EqualFold(key, "User-Agent") {
			continue
		}
		req.Header.Set(key, v)
	}
	req.Header.Set("User-Agent", model.UserAgent())

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载在线字幕失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("下载在线字幕失败（HTTP %d）", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxOnlineSubtitleBytes+1))
	if err != nil {
		return "", fmt.Errorf("读取在线字幕内容失败：%w", err)
	}
	if len(data) == 0 {
		return "", errors.New("下载到的字幕文件为空")
	}
	if len(data) > maxOnlineSubtitleBytes {
		return "", fmt.Errorf("字幕文件超过 %d MiB 上限", maxOnlineSubtitleBytes>>20)
	}

	subDir := filepath.Join(cacheDir, "subtitles")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		return "", err
	}

	// 检测是否为 ZIP 压缩包（PK\x03\x04）
	var ext string
	if len(data) >= 4 && data[0] == 0x50 && data[1] == 0x4B && data[2] == 0x03 && data[3] == 0x04 {
		extracted, extractedExt, zErr := extractBestSubtitleFromZIP(data)
		if zErr != nil {
			return "", zErr
		}
		data = extracted
		ext = extractedExt
	} else {
		ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(formatHint), "."))
		if ext == "" || ext == "zip" {
			ext = inferSubExtFromURL(rawURL)
		}
		if ext == "zip" {
			ext = "srt"
		}
		// 内容嗅探：以 [Script Info] 开头则判定为 .ass
		if strings.Contains(string(data[:min(256, len(data))]), "[Script Info]") {
			ext = "ass"
		}
	}

	sum := sha1.Sum(data)
	outPath := filepath.Join(subDir, "online-"+hex.EncodeToString(sum[:8])+"."+ext)
	tmp := outPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return outPath, nil
}

func extractBestSubtitleFromZIP(zipBytes []byte) ([]byte, string, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, "", fmt.Errorf("解压字幕压缩包失败：%w", err)
	}

	type cand struct {
		file  *zip.File
		ext   string
		score int
	}
	var cands []cand
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(filepath.Base(f.Name), ".") || strings.Contains(f.Name, "__MACOSX") {
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(f.Name), "."))
		if ext != "ass" && ext != "ssa" && ext != "srt" && ext != "vtt" {
			continue
		}
		sc := 0
		if ext == "ass" || ext == "ssa" {
			sc += 20
		}
		low := strings.ToLower(f.Name)
		if strings.Contains(low, "简") || strings.Contains(low, "chs") || strings.Contains(low, "sc") || strings.Contains(low, "zh-hans") {
			sc += 40
		} else if strings.Contains(low, "中") || strings.Contains(low, "zh") || strings.Contains(low, "chi") || strings.Contains(low, "双语") {
			sc += 25
		}
		cands = append(cands, cand{file: f, ext: ext, score: sc})
	}
	if len(cands) == 0 {
		return nil, "", errors.New("压缩包内未找到 .ass / .srt / .vtt 字幕文件")
	}
	sort.SliceStable(cands, func(i, j int) bool {
		return cands[i].score > cands[j].score
	})

	rc, err := cands[0].file.Open()
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, maxOnlineSubtitleBytes))
	if err != nil {
		return nil, "", err
	}
	return raw, cands[0].ext, nil
}
