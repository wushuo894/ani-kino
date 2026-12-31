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
	"slices"
	"strings"
	"time"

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
	if err != nil || link.Scheme != "https" || link.User != nil || link.Port() != "" {
		return episodeGroupReference{}, fmt.Errorf("%w：请使用 HTTPS 剧集组链接", ErrEpisodeGroupReference)
	}
	parts := strings.Split(strings.Trim(link.Path, "/"), "/")
	switch strings.ToLower(link.Hostname()) {
	case "www.themoviedb.org", "themoviedb.org":
		for i, part := range parts {
			if part == "episode_group" && i+1 < len(parts) && !strings.Contains(parts[i+1], "://") {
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
	if len(parts) < 4 || path.Ext(strings.ToLower(parts[len(parts)-1])) != ".json" || link.RawQuery != "" {
		return episodeGroupReference{}, fmt.Errorf("%w：请选择无查询参数的 GitHub JSON 文件", ErrEpisodeGroupReference)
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

// MaxEpisodeGroupJSONSize bounds the size of a custom episode group file.
const MaxEpisodeGroupJSONSize = 4 << 20

// decodeCustomEpisodeGroup handles the shared JSON format used by local files and GitHub.
func (c *Client) decodeCustomEpisodeGroup(ctx context.Context, data []byte, tmdbID int) (tmdbGroupDetails, error) {
	var detail tmdbGroupDetails
	if len(data) > MaxEpisodeGroupJSONSize {
		return detail, fmt.Errorf("%w：JSON 超过 4 MiB", ErrEpisodeGroupUnavailable)
	}
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &detail); err != nil {
		return detail, fmt.Errorf("%w：JSON 格式无效：%v", ErrEpisodeGroupUnavailable, err)
	}
	if len(detail.Groups) == 0 {
		return detail, fmt.Errorf("%w：JSON 缺少有效的 groups", ErrEpisodeGroupUnavailable)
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
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxEpisodeGroupJSONSize+1))
	if err != nil {
		return detail, true, fmt.Errorf("%w：读取 GitHub JSON 失败：%v", ErrEpisodeGroupUnavailable, err)
	}
	detail, err = c.decodeCustomEpisodeGroup(ctx, data, tmdbID)
	return detail, true, err
}

// fillCustomGroupEpisodes resolves reference-only episodes against original TMDB season metadata.
func (c *Client) fillCustomGroupEpisodes(ctx context.Context, tmdbID int, groups []tmdbGroupPart) error {
	seasons := map[int]map[int]tmdbGroupEpisode{}
	for _, group := range groups {
		for _, episode := range group.Episodes {
			if episode.ShowID > 0 && episode.ShowID != tmdbID {
				return fmt.Errorf("%w：JSON 引用了当前作品以外的 TMDB 剧集", ErrEpisodeGroupReference)
			}
			if episode.SeasonNumber != nil && *episode.SeasonNumber >= 0 && episode.EpisodeNumber > 0 && episode.Name == "" {
				seasons[*episode.SeasonNumber] = nil
			}
		}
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
			if episode.Name == "" {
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
