package danmaku

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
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
)

// FetchQuery 描述在线弹幕匹配参数。
type FetchQuery struct {
	Title         string  // 作品名称（如“葬送的芙莉莲”）
	Year          int     // 首播年份（可选，用于辅助区分同名/多季条目）
	Season        int     // 季数（电影或未分季为 0/1）
	Episode       float64 // 集数（电影可为 0/1）
	EpisodeTitle  string  // 单集标题（可选）
	FileName      string  // 原始文件名（可选，用于 match 接口）
	FilePath      string  // 本地文件绝对路径（可选，用于计算前 16MB MD5 与文件大小）
	FileSize      int64   // 文件大小（字节，可选）
	VideoDuration int     // 视频时长（秒，可选）
	MediaType     string  // series | movie
}

const (
	dandanHashSampleBytes = 16 * 1024 * 1024
	dandanEmptyFileHash   = "00000000000000000000000000000000"
)

// Client 封装兼容弹弹Play v2 与开源自建弹幕服务（danmaku-api）的 HTTP 客户端。
type Client struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// NewClient 创建在线弹幕 API 客户端（默认超时 15 秒）。
func NewClient(baseURL, apiKey string) *Client {
	return NewClientWithTimeout(baseURL, apiKey, 15*time.Second)
}

// NewClientWithTimeout 创建指定请求超时时间的在线弹幕 API 客户端。
func NewClientWithTimeout(baseURL, apiKey string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &Client{
		BaseURL: normalizeBaseURL(baseURL),
		APIKey:  strings.TrimSpace(apiKey),
		HTTP: &http.Client{
			Timeout: timeout,
		},
	}
}

func normalizeBaseURL(raw string) string {
	u := strings.TrimSpace(raw)
	u = strings.TrimRight(u, "/")
	// 若用户误填了 /api/v2 后缀，自动剥离以便统一拼装路径
	u = strings.TrimSuffix(u, "/api/v2")
	return u
}

// TestConnection 检测在线弹幕 API 连通性（请求 search/episodes 轻量探测）。
func (c *Client) TestConnection(ctx context.Context) error {
	if c.BaseURL == "" {
		return errors.New("请先填写弹幕 API 地址")
	}
	parsed, err := url.Parse(c.BaseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return errors.New("弹幕 API 地址格式无效，需以 http:// 或 https:// 开头")
	}
	endpoint := c.BaseURL + "/api/v2/search/episodes?anime=test"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	c.applyHeaders(req)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接弹幕服务器：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("弹幕服务器鉴权失败（HTTP %d），请检查 API 密钥", resp.StatusCode)
	}
	if resp.StatusCode >= 500 {
		return fmt.Errorf("弹幕服务器异常（HTTP %d）", resp.StatusCode)
	}
	return nil
}

// FetchCommentsByID 按指定弹幕分集 ID 拉取解析后的弹幕列表（供前端 Canvas 弹幕引擎渲染）。
func (c *Client) FetchCommentsByID(ctx context.Context, epID int64) ([]Comment, error) {
	if c.BaseURL == "" {
		return nil, errors.New("未配置弹幕 API 地址")
	}
	if epID <= 0 {
		return nil, errors.New("无效的弹幕分集 ID")
	}
	return c.fetchComments(ctx, epID)
}

// MatchResult 表示在线弹幕接口自动匹配命中的分集信息。
type MatchResult struct {
	EpisodeID    int64
	AnimeTitle   string
	EpisodeTitle string
	MatchMode    string // "title" | "file"
}

// FetchCommentsWithID 自动匹配剧集并拉取弹幕列表，同时返回命中的弹幕分集 ID（epid）。
func (c *Client) FetchCommentsWithID(ctx context.Context, q FetchQuery) ([]Comment, int64, error) {
	comments, matched, err := c.FetchCommentsWithMatch(ctx, q)
	return comments, matched.EpisodeID, err
}

// FetchCommentsWithMatch 自动匹配剧集并拉取弹幕列表，返回完整的匹配元数据（番剧名、分集名、分集 ID 与匹配方式）。
func (c *Client) FetchCommentsWithMatch(ctx context.Context, q FetchQuery) ([]Comment, MatchResult, error) {
	if c.BaseURL == "" {
		return nil, MatchResult{}, errors.New("未配置弹幕 API 地址")
	}
	matched, err := c.resolveEpisodeMatch(ctx, q)
	if err != nil {
		return nil, MatchResult{}, err
	}
	if matched.EpisodeID <= 0 {
		return nil, MatchResult{}, errors.New("未匹配到对应剧集弹幕")
	}
	comments, err := c.fetchComments(ctx, matched.EpisodeID)
	return comments, matched, err
}

// FetchEpisodeByIDToASSFile 按指定弹幕分集 ID 拉取并生成 ASS 文件（支持手动换源与时间轴偏移）。
func (c *Client) FetchEpisodeByIDToASSFile(ctx context.Context, epID int64, outputDir string, opts Options) (string, int, error) {
	if c.BaseURL == "" {
		return "", 0, errors.New("未配置弹幕 API 地址")
	}
	if epID <= 0 {
		return "", 0, errors.New("无效的弹幕分集 ID")
	}
	comments, err := c.fetchComments(ctx, epID)
	if err != nil {
		return "", 0, err
	}
	if len(comments) == 0 {
		return "", 0, nil
	}
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return "", 0, err
	}
	content := BuildASS(comments, opts)
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%d|%.2f", c.BaseURL, epID, opts.FontSize, opts.Opacity, opts.OffsetSec)))
	outPath := filepath.Join(outputDir, "api-"+hex.EncodeToString(sum[:8])+".danmaku.ass")
	if err := os.WriteFile(outPath, []byte(content), 0o600); err != nil {
		return "", 0, err
	}
	return outPath, len(comments), nil
}

// SearchEpisodes 按关键词搜索可供手动选择的弹幕番剧与分集列表。
func (c *Client) SearchEpisodes(ctx context.Context, sourceName, keyword string) ([]model.DanmakuSearchEpisode, error) {
	keyword = strings.TrimSpace(keyword)
	if c.BaseURL == "" || keyword == "" {
		return nil, nil
	}
	params := url.Values{}
	params.Set("anime", keyword)
	endpoint := c.BaseURL + "/api/v2/search/episodes?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	c.applyHeaders(req)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Animes []struct {
			AnimeTitle string `json:"animeTitle"`
			Episodes   []struct {
				EpisodeID    int64  `json:"episodeId"`
				EpisodeTitle string `json:"episodeTitle"`
			} `json:"episodes"`
		} `json:"animes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]model.DanmakuSearchEpisode, 0, 32)
	for _, anime := range payload.Animes {
		for _, ep := range anime.Episodes {
			if ep.EpisodeID <= 0 {
				continue
			}
			out = append(out, model.DanmakuSearchEpisode{
				SourceName:   sourceName,
				SourceURL:    c.BaseURL,
				APIKey:       c.APIKey,
				AnimeTitle:   anime.AnimeTitle,
				EpisodeID:    ep.EpisodeID,
				EpisodeTitle: ep.EpisodeTitle,
			})
			if len(out) >= 60 {
				return out, nil
			}
		}
	}
	return out, nil
}

// FetchToASSFile 自动匹配剧集并拉取在线弹幕，转换为本地缓存 ASS 文件返回路径与弹幕条数。
func (c *Client) FetchToASSFile(ctx context.Context, q FetchQuery, outputDir string, opts Options) (string, int, error) {
	assPath, cnt, _, err := c.FetchToASSFileWithID(ctx, q, outputDir, opts)
	return assPath, cnt, err
}

// FetchToASSFileWithID 自动匹配剧集并拉取在线弹幕，同时返回命中的弹幕分集 ID（epid）供切集推导复用。
func (c *Client) FetchToASSFileWithID(ctx context.Context, q FetchQuery, outputDir string, opts Options) (string, int, int64, error) {
	if c.BaseURL == "" {
		return "", 0, 0, errors.New("未配置弹幕 API 地址")
	}
	epID, err := c.resolveEpisodeID(ctx, q)
	if err != nil {
		return "", 0, 0, err
	}
	if epID <= 0 {
		return "", 0, 0, errors.New("未匹配到对应剧集弹幕")
	}
	assPath, cnt, err := c.FetchEpisodeByIDToASSFile(ctx, epID, outputDir, opts)
	return assPath, cnt, epID, err
}

func (c *Client) applyHeaders(req *http.Request) {
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("Accept", "application/json, application/xml;q=0.9, */*;q=0.8")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
		req.Header.Set("X-Api-Key", c.APIKey)
	}
}

func (c *Client) resolveEpisodeID(ctx context.Context, q FetchQuery) (int64, error) {
	m, err := c.resolveEpisodeMatch(ctx, q)
	return m.EpisodeID, err
}

func (c *Client) resolveEpisodeMatch(ctx context.Context, q FetchQuery) (MatchResult, error) {
	// 1. 优先尝试 /api/v2/search/episodes（对 Emby/Jellyfin 在线剧集匹配率最高）
	if title := strings.TrimSpace(q.Title); title != "" {
		params := url.Values{}
		queryTitle := title
		if q.Season > 1 && q.MediaType != model.MediaMovie {
			queryTitle = fmt.Sprintf("%s 第%d季", title, q.Season)
		}
		params.Set("anime", queryTitle)
		if q.MediaType == model.MediaMovie {
			params.Set("episode", "movie")
		} else if q.Episode > 0 {
			params.Set("episode", strconv.Itoa(int(q.Episode)))
		}
		if matched, err := c.searchEpisodes(ctx, params, q); err == nil && matched.EpisodeID > 0 {
			return matched, nil
		}
		// 若带“第N季”未命中，回退纯作品名再搜一次
		if queryTitle != title {
			params.Set("anime", title)
			if matched, err := c.searchEpisodes(ctx, params, q); err == nil && matched.EpisodeID > 0 {
				return matched, nil
			}
		}
	}

	// 2. 兜底尝试 /api/v2/match（补全弹弹Play 官方要求的 fileName/fileHash/fileSize/videoDuration/matchMode 参数）
	if strings.TrimSpace(q.FileName) != "" || strings.TrimSpace(q.FilePath) != "" {
		if matched, err := c.matchFile(ctx, q); err == nil && matched.EpisodeID > 0 {
			return matched, nil
		}
	}
	return MatchResult{}, nil
}

func (c *Client) searchEpisodes(ctx context.Context, params url.Values, q FetchQuery) (MatchResult, error) {
	endpoint := c.BaseURL + "/api/v2/search/episodes?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return MatchResult{}, err
	}
	c.applyHeaders(req)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return MatchResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return MatchResult{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Animes []struct {
			AnimeTitle string `json:"animeTitle"`
			Episodes   []struct {
				EpisodeID    int64  `json:"episodeId"`
				EpisodeTitle string `json:"episodeTitle"`
			} `json:"episodes"`
		} `json:"animes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return MatchResult{}, err
	}

	var (
		best      MatchResult
		bestScore = -1 << 30
		found     bool
	)
	for _, anime := range payload.Animes {
		if len(anime.Episodes) == 0 || anime.Episodes[0].EpisodeID <= 0 {
			continue
		}
		score := scoreDanmakuAnimeCandidate(anime.AnimeTitle, q)
		if !found || score > bestScore {
			found = true
			bestScore = score
			best = MatchResult{
				EpisodeID:    anime.Episodes[0].EpisodeID,
				AnimeTitle:   strings.TrimSpace(anime.AnimeTitle),
				EpisodeTitle: strings.TrimSpace(anime.Episodes[0].EpisodeTitle),
				MatchMode:    "title",
			}
		}
	}
	return best, nil
}

var (
	reSeasonCN      = regexp.MustCompile(`第\s*([一二三四五六七八九十两\d]+)\s*[季期部]`)
	reSeasonEN      = regexp.MustCompile(`(?i)(?:\bseason\s*(\d{1,2})\b|\bs(\d{1,2})\b|(\d{1,2})(?:nd|rd|th)\s+season\b)`)
	reTitleYear     = regexp.MustCompile(`[\(（](19\d{2}|20\d{2})[\)）]`)
	reDecorateTags  = regexp.MustCompile(`(?i)(?:【[^】]*】|\[[^\]]*\]|[\(（](?:19\d{2}|20\d{2})[\)）]|\bfrom\s+\S+.*$)`)
	reMovieKeywords = regexp.MustCompile(`(?i)剧场版|劇場版|电影版|電影版|\bmovie\b|\bfilm\b`)
	reExtraKeywords = regexp.MustCompile(`(?i)\bova\b|\boad\b|\bsp\b|特别篇|特別篇|总集篇|總集篇|番外|特典|预告|預告`)
)

func parseChineseOrArabicNum(raw string) int {
	raw = strings.TrimSpace(raw)
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		return n
	}
	cn := map[rune]int{
		'一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5,
		'六': 6, '七': 7, '八': 8, '九': 9, '十': 10,
	}
	runes := []rune(raw)
	if len(runes) == 1 {
		return cn[runes[0]]
	}
	if len(runes) == 2 && runes[0] == '十' {
		return 10 + cn[runes[1]]
	}
	if len(runes) == 2 && runes[1] == '十' {
		return cn[runes[0]] * 10
	}
	if len(runes) == 3 && runes[1] == '十' {
		return cn[runes[0]]*10 + cn[runes[2]]
	}
	return 0
}

// detectAnimeSeasonFromTitle 提取弹幕候选番名中显式标明的季数（未标季数返回 0）。
func detectAnimeSeasonFromTitle(title string) int {
	if m := reSeasonCN.FindStringSubmatch(title); len(m) >= 2 {
		if n := parseChineseOrArabicNum(m[1]); n > 0 {
			return n
		}
	}
	if m := reSeasonEN.FindStringSubmatch(title); len(m) >= 4 {
		for _, g := range m[1:] {
			if g != "" {
				if n, err := strconv.Atoi(g); err == nil && n > 0 {
					return n
				}
			}
		}
	}
	return 0
}

func normalizeDanmakuTitle(title string) string {
	s := reDecorateTags.ReplaceAllString(title, " ")
	s = reSeasonCN.ReplaceAllString(s, " ")
	s = reSeasonEN.ReplaceAllString(s, " ")
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Join(strings.Fields(s), "")
	return s
}

// scoreDanmakuAnimeCandidate 根据季数、媒体类型、年份与标题精确度为候选弹幕番剧打分，避免第 1 季误配到第 2/3 季。
func scoreDanmakuAnimeCandidate(animeTitle string, q FetchQuery) int {
	title := strings.TrimSpace(animeTitle)
	score := 0

	detectedSeason := detectAnimeSeasonFromTitle(title)
	isMovieCand := reMovieKeywords.MatchString(title)
	isExtraCand := reExtraKeywords.MatchString(title)
	isTVCand := strings.Contains(title, "TV动画") || strings.Contains(title, "TV動畫") || strings.Contains(strings.ToUpper(title), "TV")

	if q.MediaType == model.MediaMovie {
		if isMovieCand {
			score += 80
		} else if isTVCand {
			score -= 30
		}
		if detectedSeason >= 2 {
			score -= 50
		}
	} else if q.Season == 0 {
		// 特别篇 / OVA（Season 0）
		if isExtraCand {
			score += 60
		}
	} else {
		wantSeason := q.Season
		if wantSeason <= 0 {
			wantSeason = 1
		}
		if wantSeason == 1 {
			if detectedSeason == 0 || detectedSeason == 1 {
				score += 120
			} else {
				// 明确是第 2/3/... 季时重罚，彻底避免 S01 误匹配到第二季
				score -= 140
			}
		} else {
			if detectedSeason == wantSeason {
				score += 140
			} else if detectedSeason == 0 {
				score -= 60
			} else {
				score -= 120
			}
		}
		if isMovieCand || isExtraCand {
			score -= 80
		}
		if isTVCand {
			score += 15
		}
	}

	// 年份辅助校验（尤其在第一季/电影存在新旧翻拍或续季时非常有效）
	if q.Year > 0 {
		if m := reTitleYear.FindStringSubmatch(title); len(m) >= 2 {
			if candYear, err := strconv.Atoi(m[1]); err == nil && candYear > 0 {
				if q.MediaType == model.MediaMovie || q.Season <= 1 {
					diff := candYear - q.Year
					if diff < 0 {
						diff = -diff
					}
					switch {
					case diff == 0:
						score += 45
					case diff == 1:
						score += 15
					default:
						score -= 25
					}
				}
			}
		}
	}

	// 清理装饰标签后的核心标题匹配度
	wantNorm := normalizeDanmakuTitle(q.Title)
	candNorm := normalizeDanmakuTitle(title)
	if wantNorm != "" && candNorm != "" {
		if candNorm == wantNorm {
			score += 50
		} else if strings.HasPrefix(candNorm, wantNorm) || strings.HasPrefix(wantNorm, candNorm) {
			score += 20
		}
		// 轻微惩罚冗余后缀长度
		if extra := len([]rune(candNorm)) - len([]rune(wantNorm)); extra > 0 {
			if extra > 20 {
				extra = 20
			}
			score -= extra
		}
	}

	return score
}

// computeDandanFileHash 按弹弹Play 官方规范计算本地视频前 16MB 数据的 MD5（32 位小写十六进制）与文件大小。
func computeDandanFileHash(filePath string) (string, int64, bool) {
	p := strings.TrimSpace(filePath)
	if p == "" || strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
		return "", 0, false
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() || st.Size() <= 0 {
		return "", 0, false
	}
	f, err := os.Open(p)
	if err != nil {
		return "", 0, false
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, io.LimitReader(f, dandanHashSampleBytes)); err != nil {
		return "", 0, false
	}
	return hex.EncodeToString(h.Sum(nil)), st.Size(), true
}

func (c *Client) matchFile(ctx context.Context, q FetchQuery) (MatchResult, error) {
	fileName := strings.TrimSpace(q.FileName)
	if fileName == "" && strings.TrimSpace(q.FilePath) != "" {
		fileName = filepath.Base(strings.TrimSpace(q.FilePath))
	}
	if fileName == "" {
		return MatchResult{}, nil
	}

	fileHash := dandanEmptyFileHash
	fileSize := q.FileSize
	if fileSize < 0 {
		fileSize = 0
	}
	videoDuration := q.VideoDuration
	if videoDuration < 0 {
		videoDuration = 0
	}
	matchMode := "fileNameOnly"
	if h, sz, ok := computeDandanFileHash(q.FilePath); ok {
		fileHash = h
		fileSize = sz
		matchMode = "hashAndFileName"
	}

	payloadReq := struct {
		FileName      string `json:"fileName"`
		FileHash      string `json:"fileHash"`
		FileSize      int64  `json:"fileSize"`
		VideoDuration int    `json:"videoDuration"`
		MatchMode     string `json:"matchMode"`
	}{
		FileName:      fileName,
		FileHash:      fileHash,
		FileSize:      fileSize,
		VideoDuration: videoDuration,
		MatchMode:     matchMode,
	}
	body, _ := json.Marshal(payloadReq)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/v2/match", bytes.NewReader(body))
	if err != nil {
		return MatchResult{}, err
	}
	c.applyHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return MatchResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return MatchResult{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Matches []struct {
			EpisodeID    int64  `json:"episodeId"`
			AnimeTitle   string `json:"animeTitle"`
			EpisodeTitle string `json:"episodeTitle"`
		} `json:"matches"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return MatchResult{}, err
	}
	if len(payload.Matches) > 0 {
		m := payload.Matches[0]
		return MatchResult{
			EpisodeID:    m.EpisodeID,
			AnimeTitle:   strings.TrimSpace(m.AnimeTitle),
			EpisodeTitle: strings.TrimSpace(m.EpisodeTitle),
			MatchMode:    "file",
		}, nil
	}
	return MatchResult{}, nil
}

func (c *Client) fetchComments(ctx context.Context, episodeID int64) ([]Comment, error) {
	endpoint := fmt.Sprintf("%s/api/v2/comment/%d?withRelated=true&chConvert=1", c.BaseURL, episodeID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	c.applyHeaders(req)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("拉取弹幕失败（HTTP %d）", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	return ParseAPIComments(raw)
}

// ParseAPIComments 解析弹弹Play v2 JSON 格式弹幕（"p":"时间,模式,颜色,用户ID", "m":"内容"）。
func ParseAPIComments(raw []byte) ([]Comment, error) {
	var payload struct {
		Comments []struct {
			P string `json:"p"`
			M string `json:"m"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	out := make([]Comment, 0, len(payload.Comments))
	for _, it := range payload.Comments {
		text := strings.TrimSpace(it.M)
		if text == "" || it.P == "" {
			continue
		}
		parts := strings.Split(it.P, ",")
		if len(parts) < 3 {
			continue
		}
		sec, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		if err != nil || sec < 0 {
			continue
		}
		mode, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
		if mode != 1 && mode != 4 && mode != 5 {
			mode = 1
		}
		color, _ := strconv.Atoi(strings.TrimSpace(parts[2]))
		if color <= 0 {
			color = 0xFFFFFF
		}
		out = append(out, Comment{
			TimeSec: sec,
			Mode:    mode,
			Color:   color,
			Text:    text,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].TimeSec < out[j].TimeSec
	})
	return out, nil
}
