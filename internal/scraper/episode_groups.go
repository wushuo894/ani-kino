package scraper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wushuo894/ani-kino/internal/netproxy"
)

var (
	ErrEpisodeGroupUnavailable = errors.New("剧集组不可用")
	ErrEpisodeGroupReference   = errors.New("剧集组引用无效")
)

type tmdbGroupEpisode struct {
	Order         *int   `json:"order"`
	EpisodeNumber int    `json:"episode_number"`
	SeasonNumber  *int   `json:"season_number"`
	ShowID        int    `json:"show_id"`
	Name          string `json:"name"`
	Overview      string `json:"overview"`
	AirDate       string `json:"air_date"`
	Runtime       int    `json:"runtime"`
	StillPath     string `json:"still_path"`
}

type tmdbGroupPart struct {
	Name     string             `json:"name"`
	Overview string             `json:"overview"`
	AirDate  string             `json:"air_date"`
	Order    int                `json:"order"`
	Episodes []tmdbGroupEpisode `json:"episodes"`
}

type tmdbGroupDetails struct {
	Groups []tmdbGroupPart `json:"groups"`
}

type episodeGroupReference struct {
	id  string
	raw *url.URL
}

// NormalizeEpisodeGroupReference accepts official IDs or links and GitHub-hosted custom JSON.
func NormalizeEpisodeGroupReference(raw string) (string, bool, error) {
	ref, err := parseEpisodeGroupReference(raw)
	switch {
	case err != nil:
		return "", false, err
	case ref.raw != nil:
		return ref.raw.String(), true, nil
	default:
		return ref.id, false, nil
	}
}

// parseEpisodeGroupReference keeps custom group downloads on the GitHub raw-content origin.
func parseEpisodeGroupReference(raw string) (episodeGroupReference, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return episodeGroupReference{}, nil
	}
	if len(raw) > 2048 {
		return episodeGroupReference{}, fmt.Errorf("%w：地址过长", ErrEpisodeGroupReference)
	}
	if !strings.Contains(raw, "://") {
		if len(raw) <= 128 && strings.IndexFunc(raw, func(r rune) bool {
			return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_')
		}) == -1 {
			return episodeGroupReference{id: raw}, nil
		}
		return episodeGroupReference{}, fmt.Errorf("%w：请输入 TMDB 剧集组 ID 或 GitHub JSON 链接", ErrEpisodeGroupReference)
	}
	link, err := url.Parse(raw)
	if err != nil || link.Scheme != "https" || link.User != nil || link.Host != link.Hostname() {
		return episodeGroupReference{}, fmt.Errorf("%w：请使用 HTTPS 剧集组链接", ErrEpisodeGroupReference)
	}
	// 检查解码后的路径，同时保留中文文件名和含斜线的分支名。
	if !utf8.ValidString(link.Path) || strings.Contains(link.Path, "\\") || strings.IndexFunc(link.Path, unicode.IsControl) >= 0 {
		return episodeGroupReference{}, fmt.Errorf("%w：链接路径无效", ErrEpisodeGroupReference)
	}
	parts := strings.Split(strings.TrimPrefix(link.Path, "/"), "/")
	switch strings.ToLower(link.Hostname()) {
	case "www.themoviedb.org", "themoviedb.org":
		for i, part := range parts {
			if part == "episode_group" && i+1 < len(parts) && !strings.Contains(parts[i+1], "://") && strings.TrimSpace(parts[i+1]) != "" {
				return parseEpisodeGroupReference(parts[i+1])
			}
		}
		return episodeGroupReference{}, fmt.Errorf("%w：TMDB 链接没有剧集组 ID", ErrEpisodeGroupReference)
	case "github.com":
		if len(parts) >= 5 && (parts[2] == "blob" || parts[2] == "raw") {
			parts = append(parts[:2], parts[3:]...)
		} else {
			return episodeGroupReference{}, fmt.Errorf("%w：请选择 GitHub 上的 JSON 文件", ErrEpisodeGroupReference)
		}
	case "raw.githubusercontent.com":
	default:
		return episodeGroupReference{}, fmt.Errorf("%w：自定义剧集组支持 GitHub JSON 文件", ErrEpisodeGroupReference)
	}
	if len(parts) < 4 || path.Ext(strings.ToLower(parts[len(parts)-1])) != ".json" || link.RawQuery != "" || link.ForceQuery || link.Fragment != "" {
		return episodeGroupReference{}, fmt.Errorf("%w：请使用不带查询参数或锚点的 GitHub JSON 链接", ErrEpisodeGroupReference)
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return episodeGroupReference{}, fmt.Errorf("%w：无效的 GitHub 文件路径", ErrEpisodeGroupReference)
		}
	}
	return episodeGroupReference{raw: &url.URL{
		Scheme: "https", Host: "raw.githubusercontent.com", Path: "/" + strings.Join(parts, "/"),
	}}, nil
}

// 自定义 JSON 使用独立的 HTTP 客户端，禁止重定向及复用 TMDB 身份信息。
var episodeGroupHTTP = http.Client{
	Transport:     netproxy.SharedTransport(false),
	Timeout:       12 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// 本地和远程自定义剧集组共用大小、解析条目数和请求数量上限。
const (
	MaxEpisodeGroupJSONSize = 4 << 20
	maxCustomGroups         = 512
	maxCustomEpisodes       = 20_000
	maxCustomSeasonRequests = 128
)

// 剧照沿用 TMDB 的 /文件名 格式，图片来源由用户配置的图片服务决定。
var groupStillPath = regexp.MustCompile(`(?i)^/[a-z0-9_-]{1,240}\.(jpe?g|png|webp|avif)$`)

// decodeGroupArray 按条解码已经过 JSON 语法检查的数组，避免在限制条数前分配整个结构体切片。
func decodeGroupArray[T any](raw json.RawMessage, remaining int) ([]T, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return nil, fmt.Errorf("%w：groups 和 episodes 必须是数组", ErrEpisodeGroupUnavailable)
	}
	var items []T
	for dec.More() {
		if len(items) >= remaining {
			return nil, fmt.Errorf("%w：剧集组最多支持 %d 季、%d 集", ErrEpisodeGroupUnavailable, maxCustomGroups, maxCustomEpisodes)
		}
		var item T
		if err := dec.Decode(&item); err != nil {
			return nil, fmt.Errorf("%w：季或分集字段格式无效", ErrEpisodeGroupUnavailable)
		}
		items = append(items, item)
	}
	return items, nil
}

// decodeCustomEpisodeGroup 分批解析目录文件和 GitHub 文件，确认全部条目有效后才补充原始季信息。
func (c *Client) decodeCustomEpisodeGroup(ctx context.Context, data []byte, tmdbID int) (tmdbGroupDetails, error) {
	var detail tmdbGroupDetails
	if len(data) > MaxEpisodeGroupJSONSize {
		return detail, fmt.Errorf("%w：JSON 超过 4 MiB", ErrEpisodeGroupUnavailable)
	}
	// 先保留原始数组，让每个分组共享同一份分集总数预算。错误中不回显文件内容。
	var payload struct {
		Groups json.RawMessage `json:"groups"`
	}
	if !utf8.Valid(data) || json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &payload) != nil {
		return detail, fmt.Errorf("%w：JSON 格式无效", ErrEpisodeGroupUnavailable)
	}
	type rawGroup struct {
		tmdbGroupPart
		Episodes json.RawMessage `json:"episodes"`
	}
	groups, err := decodeGroupArray[rawGroup](payload.Groups, maxCustomGroups)
	if err != nil {
		return detail, err
	}
	remaining := maxCustomEpisodes
	for _, group := range groups {
		episodes, err := decodeGroupArray[tmdbGroupEpisode](group.Episodes, remaining)
		if err != nil {
			return tmdbGroupDetails{}, err
		}
		remaining -= len(episodes)
		group.tmdbGroupPart.Episodes = episodes
		detail.Groups = append(detail.Groups, group.tmdbGroupPart)
	}
	if remaining == maxCustomEpisodes {
		return detail, fmt.Errorf("%w：JSON 缺少有效分集", ErrEpisodeGroupUnavailable)
	}
	return detail, c.fillCustomGroupEpisodes(ctx, tmdbID, detail.Groups)
}

// readEpisodeGroup fetches public custom JSON without reusing the authenticated TMDB client.
func (c *Client) readEpisodeGroup(ctx context.Context, reference string, tmdbID int) (tmdbGroupDetails, bool, error) {
	var detail tmdbGroupDetails
	ref, err := parseEpisodeGroupReference(reference)
	if err != nil {
		return detail, false, err
	}
	if ref.raw == nil {
		err := c.getJSON(ctx, "/tv/episode_group/"+url.PathEscape(ref.id), nil, &detail)
		var status tmdbResponseStatus
		if errors.As(err, &status) && int(status) == http.StatusNotFound {
			return detail, false, fmt.Errorf("%w：TMDB 未找到组 %s，请重新选择或恢复默认播出季", ErrEpisodeGroupUnavailable, ref.id)
		}
		if err != nil {
			return detail, false, fmt.Errorf("加载 TMDB 剧集组失败：%w", err)
		}
		return detail, false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ref.raw.String(), nil)
	if err != nil {
		return detail, true, ErrEpisodeGroupReference
	}
	resp, err := c.episodeGroupHTTP.Do(req)
	if err != nil {
		return detail, true, fmt.Errorf("%w：无法下载 GitHub JSON", ErrEpisodeGroupUnavailable)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return detail, true, fmt.Errorf("%w：GitHub 返回 HTTP %d", ErrEpisodeGroupUnavailable, resp.StatusCode)
	}
	// 已知长度时提前结束，未知长度或自动解压时仍按实际读取量限制。
	if resp.ContentLength > MaxEpisodeGroupJSONSize {
		return detail, true, fmt.Errorf("%w：JSON 超过 4 MiB", ErrEpisodeGroupUnavailable)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxEpisodeGroupJSONSize+1))
	if err != nil {
		return detail, true, fmt.Errorf("%w：读取 GitHub JSON 失败（%s）", ErrEpisodeGroupUnavailable, netproxy.DiagnosticError(err))
	}
	detail, err = c.decodeCustomEpisodeGroup(ctx, data, tmdbID)
	return detail, true, err
}

// fillCustomGroupEpisodes resolves reference-only episodes against original TMDB season metadata.
func (c *Client) fillCustomGroupEpisodes(ctx context.Context, tmdbID int, groups []tmdbGroupPart) error {
	// 只限制目标位置的重复，保留一集原片拆成多集的合法映射。第 0 季表示特别篇。
	seasons := map[int]map[int]tmdbGroupEpisode{}
	seenGroups := map[int]bool{}
	for _, group := range groups {
		if group.Order < 0 || group.Order > 9999 || seenGroups[group.Order] {
			return fmt.Errorf("%w：季号重复或无效", ErrEpisodeGroupUnavailable)
		}
		seenGroups[group.Order] = true
		orders := map[int]bool{}
		for _, episode := range group.Episodes {
			if episode.ShowID < 0 || (episode.ShowID > 0 && episode.ShowID != tmdbID) {
				return fmt.Errorf("%w：JSON 引用了当前作品以外的 TMDB 剧集", ErrEpisodeGroupReference)
			}
			if episode.Order != nil {
				order := *episode.Order
				if order < 0 || order >= maxCustomEpisodes || orders[order] {
					return fmt.Errorf("%w：组内集号重复或无效", ErrEpisodeGroupUnavailable)
				}
				orders[order] = true
			}
			if episode.SeasonNumber != nil && (*episode.SeasonNumber < 0 || *episode.SeasonNumber > 9999) || episode.EpisodeNumber < 0 || episode.EpisodeNumber > maxCustomEpisodes {
				return fmt.Errorf("%w：原始季号或集号无效", ErrEpisodeGroupReference)
			}
			if episode.StillPath != "" && !groupStillPath.MatchString(episode.StillPath) {
				return fmt.Errorf("%w：剧照路径应为 TMDB 图片文件名", ErrEpisodeGroupReference)
			}
			if strings.TrimSpace(episode.Name) == "" {
				if episode.SeasonNumber == nil || episode.EpisodeNumber == 0 {
					return fmt.Errorf("%w：无标题分集需要指定原始季号和集号", ErrEpisodeGroupReference)
				}
				seasons[*episode.SeasonNumber] = nil
			}
		}
		// 省略 order 的条目会排在显式排序的条目后面，按排序后的位置自动编号。
		for i := len(orders); i < len(group.Episodes); i++ {
			if orders[i] {
				return fmt.Errorf("%w：自动集号和指定集号冲突", ErrEpisodeGroupUnavailable)
			}
		}
	}
	if len(seasons) > maxCustomSeasonRequests {
		return fmt.Errorf("%w：最多补充 %d 个原始季的信息", ErrEpisodeGroupUnavailable, maxCustomSeasonRequests)
	}
	seasonNumbers := make([]int, 0, len(seasons))
	for number := range seasons {
		seasonNumbers = append(seasonNumbers, number)
	}
	slices.Sort(seasonNumbers)
	for _, number := range seasonNumbers {
		var season struct {
			Episodes []tmdbGroupEpisode `json:"episodes"`
		}
		if err := c.getJSON(ctx, fmt.Sprintf("/tv/%d/season/%d", tmdbID, number), nil, &season); err != nil {
			return fmt.Errorf("%w：无法读取 JSON 引用的 TMDB 第 %d 季：%w", ErrEpisodeGroupUnavailable, number, err)
		}
		episodes := make(map[int]tmdbGroupEpisode, len(season.Episodes))
		for _, episode := range season.Episodes {
			episodes[episode.EpisodeNumber] = episode
		}
		seasons[number] = episodes
	}
	for _, group := range groups {
		for i := range group.Episodes {
			episode := &group.Episodes[i]
			if episode.SeasonNumber == nil || episode.EpisodeNumber <= 0 {
				continue
			}
			origin, ok := seasons[*episode.SeasonNumber][episode.EpisodeNumber]
			if !ok {
				continue
			}
			if strings.TrimSpace(episode.Name) == "" {
				episode.Name = origin.Name
			}
			if episode.Overview == "" {
				episode.Overview = origin.Overview
			}
			if episode.AirDate == "" {
				episode.AirDate = origin.AirDate
			}
			if episode.Runtime == 0 {
				episode.Runtime = origin.Runtime
			}
			if episode.StillPath == "" {
				episode.StillPath = origin.StillPath
			}
		}
	}
	return nil
}
