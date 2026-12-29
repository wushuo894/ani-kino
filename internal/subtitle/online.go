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
	"regexp"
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
}

// OnlineProvider 是所有在线字幕源（内置迅雷与 type=="subtitle" 插件）的统一抽象接口。
type OnlineProvider interface {
	ID() string
	Name() string
	Search(ctx context.Context, req OnlineSearchRequest) ([]model.OnlineSubtitleItem, error)
	ResolveDownload(ctx context.Context, item model.OnlineSubtitleItem) (string, map[string]string, error)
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
		Transport: netproxy.SharedTransport(false),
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

// ResolveDownload 返回搜索结果附带的迅雷字幕下载地址和请求头。
func (x *XunleiProvider) ResolveDownload(_ context.Context, item model.OnlineSubtitleItem) (string, map[string]string, error) {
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
	if ext == "zip" || model.IsSubtitleExtension(ext) {
		return ext
	}
	return "srt"
}

// OnlineDownloadHint 供在线字幕压缩包解压时按当前播放季/集精准挑选对应分集字幕。
type OnlineDownloadHint struct {
	Season  int
	Episode float64
}

// DownloadOnlineSubtitle 下载在线字幕，自动从 ZIP 中挑选当前内核兼容的分集字幕。
func DownloadOnlineSubtitle(
	ctx context.Context,
	downloadURL string,
	headers map[string]string,
	formatHint string,
	cacheDir string,
	hints ...OnlineDownloadHint,
) (string, error) {
	rawURL := strings.TrimSpace(downloadURL)
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return "", errors.New("无效的字幕下载地址")
	}
	if cacheDir == "" {
		return "", errors.New("缺少字幕缓存目录")
	}

	client := &http.Client{
		Transport: netproxy.SharedTransport(false),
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
	var hint OnlineDownloadHint
	if len(hints) > 0 {
		hint = hints[0]
	}
	var ext string
	var vobSubData []byte
	if len(data) >= 4 && data[0] == 0x50 && data[1] == 0x4B && data[2] == 0x03 && data[3] == 0x04 {
		extracted, extractedExt, zErr := extractBestSubtitleFromZIP(data, hint, &vobSubData)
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

	switch ext {
	case "subrip":
		ext = "srt"
	case "webvtt":
		ext = "vtt"
	}
	if !model.IsSubtitleExtension(ext) {
		return "", errors.New("字幕下载源返回了未知格式")
	}
	if ext == "idx" && len(vobSubData) == 0 {
		return "", errors.New("VobSub 字幕需要配套的 IDX 和 SUB 文件")
	}
	hash := sha1.New()
	_, _ = hash.Write(data)
	_, _ = hash.Write(vobSubData)
	base := filepath.Join(subDir, "online-"+hex.EncodeToString(hash.Sum(nil)[:8]))
	if len(vobSubData) != 0 {
		if err := writeOnlineSubtitle(base+".sub", vobSubData); err != nil {
			return "", err
		}
	}
	outPath := base + "." + ext
	if err := writeOnlineSubtitle(outPath, data); err != nil {
		return "", err
	}
	return outPath, nil
}

// writeOnlineSubtitle 用同目录的独立临时文件原子发布字幕，避免并发下载互相覆盖文件内容。
func writeOnlineSubtitle(file string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(file), ".subtitle-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), file)
}

var (
	reZipCleanTech = regexp.MustCompile(`(?i)\b\d+(?:p|i|bit|fps)\b|[xh][. ]?26[45]\b|(?:19|20)\d{2}\b`)
	reZipSeasonEp  = regexp.MustCompile(`(?i)\bs(\d{1,2})\s*[._-]?\s*e(\d{1,4}(?:\.\d+)?)\b`)
	reZipSeason    = regexp.MustCompile(`(?i)(?:\bs(\d{1,2})\b|\bseason\s*(\d{1,2})\b|第\s*(\d{1,2})\s*[季期])`)
	reZipEpCN      = regexp.MustCompile(`第\s*(\d{1,4}(?:\.\d+)?)\s*[话話集]`)
	reZipEpEN      = regexp.MustCompile(`(?i)(?:^|[^a-z])ep?[._\-\s]?(\d{1,4}(?:\.\d+)?)(?:v\d+)?(?:$|[^0-9])`)
	reZipEpBare    = regexp.MustCompile(`(?:^|[\s._\-\[【(])(\d{1,3}(?:\.\d+)?)(?:v\d+)?(?:$|[\s._\-\]】)])`)
)

func hasSubtitleToken(low, token string) bool {
	if token == "" || low == "" {
		return false
	}
	start := 0
	for {
		idx := strings.Index(low[start:], token)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(token)
		leftOK := pos == 0 || !isASCIILetter(low[pos-1])
		rightOK := end == len(low) || !isASCIILetter(low[end])
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func parseZipSubtitleSeasonEp(name string) (season int, hasSeason bool, episode float64, hasEpisode bool) {
	base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	cleaned := reZipCleanTech.ReplaceAllString(base, " ")
	if m := reZipSeasonEp.FindStringSubmatch(cleaned); len(m) == 3 {
		if s, err := strconv.Atoi(m[1]); err == nil {
			season, hasSeason = s, true
		}
		if e, err := strconv.ParseFloat(m[2], 64); err == nil {
			episode, hasEpisode = e, true
		}
		return
	}
	if m := reZipSeason.FindStringSubmatch(cleaned); len(m) >= 4 {
		for _, g := range m[1:] {
			if g != "" {
				if s, err := strconv.Atoi(g); err == nil {
					season, hasSeason = s, true
					break
				}
			}
		}
	}
	if m := reZipEpCN.FindStringSubmatch(cleaned); len(m) == 2 {
		if e, err := strconv.ParseFloat(m[1], 64); err == nil {
			episode, hasEpisode = e, true
			return
		}
	}
	if m := reZipEpEN.FindStringSubmatch(cleaned); len(m) == 2 {
		if e, err := strconv.ParseFloat(m[1], 64); err == nil {
			episode, hasEpisode = e, true
			return
		}
	}
	noSeason := reZipSeason.ReplaceAllString(cleaned, " ")
	if m := reZipEpBare.FindStringSubmatch(noSeason); len(m) == 2 {
		if e, err := strconv.ParseFloat(m[1], 64); err == nil {
			episode, hasEpisode = e, true
		}
	}
	return
}

func extractBestSubtitleFromZIP(zipBytes []byte, hint OnlineDownloadHint, paired ...*[]byte) ([]byte, string, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, "", fmt.Errorf("解压字幕压缩包失败：%w", err)
	}

	type cand struct {
		file  *zip.File
		pair  *zip.File
		ext   string
		score int
	}
	entries := make(map[string]*zip.File, len(zr.File))
	for _, file := range zr.File {
		if !file.FileInfo().IsDir() {
			entries[subtitleArchiveKey(file.Name)] = file
		}
	}
	var cands []cand
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(filepath.Base(f.Name), ".") || strings.Contains(f.Name, "__MACOSX") {
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(f.Name), "."))
		if !model.IsSubtitleExtension(ext) {
			continue
		}
		key := subtitleArchiveKey(f.Name)
		stem := strings.TrimSuffix(key, "."+ext)
		var pair *zip.File
		switch ext {
		case "idx":
			pair = entries[stem+".sub"]
			if pair == nil {
				continue
			}
		case "sub":
			if entries[stem+".idx"] != nil {
				continue
			}
		}
		sc := 0
		if ext == "ass" || ext == "ssa" {
			sc += 20
		}
		low := strings.ToLower(f.Name)
		// 简体优先，并使用词边界校验 sc/tc/zh，避免 disc/screen/script 等英文单词误判
		if strings.Contains(low, "简") ||
			strings.Contains(low, "chs") ||
			strings.Contains(low, "hans") ||
			strings.Contains(low, "jpsc") ||
			strings.Contains(low, "scjp") ||
			hasSubtitleToken(low, "sc") {
			sc += 40
		} else if strings.Contains(low, "繁") ||
			strings.Contains(low, "cht") ||
			strings.Contains(low, "hant") ||
			strings.Contains(low, "中") ||
			strings.Contains(low, "双语") ||
			hasSubtitleToken(low, "tc") ||
			hasSubtitleToken(low, "zh") ||
			hasSubtitleToken(low, "chi") {
			sc += 25
		}

		// 若为整季字幕压缩包，优先按当前播放季号与集号精准挑选对应分集
		if hint.Episode > 0 {
			candSeason, hasSeason, candEp, hasEp := parseZipSubtitleSeasonEp(f.Name)
			if hasEp {
				if candEp == hint.Episode {
					sc += 200
				} else {
					sc -= 180
				}
			}
			if hasSeason && hint.Season > 0 {
				if candSeason == hint.Season {
					sc += 40
				} else {
					sc -= 150
				}
			}
		}

		cands = append(cands, cand{file: f, pair: pair, ext: ext, score: sc})
	}
	if len(cands) == 0 {
		return nil, "", errors.New("压缩包内未找到可播放的外挂字幕")
	}
	sort.SliceStable(cands, func(i, j int) bool {
		return cands[i].score > cands[j].score
	})

	winner := cands[0]
	if winner.pair != nil && len(paired) != 0 && paired[0] != nil {
		data, err := readSubtitleArchiveFile(winner.pair)
		if err != nil {
			return nil, "", err
		}
		*paired[0] = data
	}
	raw, err := readSubtitleArchiveFile(winner.file)
	return raw, winner.ext, err
}

// subtitleArchiveKey 只用于查找同目录的 VobSub 配对项，ZIP 内的路径从不直接落盘。
func subtitleArchiveKey(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, "\\", "/"))
}

// readSubtitleArchiveFile 限制单个字幕项解压后的大小。
func readSubtitleArchiveFile(file *zip.File) ([]byte, error) {
	rc, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, maxOnlineSubtitleBytes+1))
	if len(raw) > maxOnlineSubtitleBytes {
		return nil, errors.New("压缩包中的字幕文件过大")
	}
	return raw, err
}
