package bangumi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const apiBase = "https://api.bgm.tv"

// Client 封装 Bangumi v0 REST API，用于验证个人 Access Token 与观影进度自动点格子。
type Client struct {
	httpClient *http.Client
}

// NewClient 创建 Bangumi 客户端。
func NewClient() *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

// GetMe 验证 Access Token 并返回当前 Bangumi 用户信息。
func (c *Client) GetMe(ctx context.Context, token string) (*model.BangumiUser, error) {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return nil, errors.New("请填写 Bangumi Access Token")
	}
	var raw struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
		Nickname string `json:"nickname"`
		Avatar   struct {
			Medium string `json:"medium"`
			Small  string `json:"small"`
		} `json:"avatar"`
	}
	if err := c.doJSON(ctx, http.MethodGet, apiBase+"/v0/me", tok, nil, &raw); err != nil {
		return nil, err
	}
	avatar := raw.Avatar.Medium
	if avatar == "" {
		avatar = raw.Avatar.Small
	}
	return &model.BangumiUser{
		ID:       raw.ID,
		Username: raw.Username,
		Nickname: raw.Nickname,
		Avatar:   avatar,
	}, nil
}

// AnimeRelation 描述 Bangumi 中明确关联的动画作品。
type AnimeRelation struct {
	ID       int    `json:"id"`
	Type     int    `json:"type"`
	Name     string `json:"name"`
	NameCN   string `json:"name_cn"`
	Relation string `json:"relation"`
}

// SubjectTitles 读取 ID 对应的中文和原始标题，用作媒体库搜索候选。
func (c *Client) SubjectTitles(ctx context.Context, id int) ([]string, error) {
	var subject AnimeRelation
	err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("%s/v0/subjects/%d", apiBase, id), "", nil, &subject)
	if err != nil {
		return nil, err
	}
	return []string{subject.NameCN, subject.Name}, nil
}

// ListAnimeRelations 读取一个动画条目的前传、续作和外传关系。
func (c *Client) ListAnimeRelations(ctx context.Context, id int) ([]AnimeRelation, error) {
	var raw []AnimeRelation
	err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("%s/v0/subjects/%d/subjects", apiBase, id), "", nil, &raw)
	if err != nil {
		return nil, err
	}
	out := make([]AnimeRelation, 0, len(raw))
	for _, r := range raw {
		if r.Type != 2 || r.ID <= 0 || r.ID == id {
			continue
		}
		switch r.Relation {
		case "前传", "续集", "续作", "外传", "番外篇", "番外":
			out = append(out, r)
		}
	}
	return out, nil
}

// SyncEpisodeWatched 根据番剧标题与集数匹配 Bangumi 条目并标记对应本篇分集为「看过」（type=2）。
func (c *Client) SyncEpisodeWatched(ctx context.Context, token, title, originalTitle string, epNum float64) (string, error) {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return "", errors.New("未配置 Bangumi Access Token")
	}
	keyword := strings.TrimSpace(title)
	if keyword == "" {
		keyword = strings.TrimSpace(originalTitle)
	}
	if keyword == "" {
		return "", errors.New("缺少番剧标题，无法匹配 Bangumi 条目")
	}

	subjectID, subjectName, err := c.searchAnimeSubject(ctx, tok, keyword)
	if err != nil && originalTitle != "" && originalTitle != keyword {
		subjectID, subjectName, err = c.searchAnimeSubject(ctx, tok, originalTitle)
	}
	if err != nil {
		return "", err
	}

	// 确保条目在「在看」收藏中（type=3），避免未收藏条目无法点格子
	_ = c.doJSON(ctx, http.MethodPost, fmt.Sprintf("%s/v0/users/-/collections/%d", apiBase, subjectID), tok, map[string]any{
		"type": 3,
	}, nil)

	epInt := int(math.Round(epNum))
	if epInt <= 0 {
		epInt = 1
	}

	epID, err := c.findEpisodeID(ctx, tok, subjectID, epInt)
	if err != nil {
		return "", err
	}

	// PUT /v0/users/-/collections/-/episodes/{episode_id} with {"type": 2} (看过)
	endpoint := fmt.Sprintf("%s/v0/users/-/collections/-/episodes/%d", apiBase, epID)
	if err := c.doJSON(ctx, http.MethodPut, endpoint, tok, map[string]int{"type": 2}, nil); err != nil {
		return "", fmt.Errorf("更新 Bangumi 进度失败：%w", err)
	}
	return fmt.Sprintf("已同步 Bangumi：%s 第 %d 话", subjectName, epInt), nil
}

func (c *Client) searchAnimeSubject(ctx context.Context, token, keyword string) (int64, string, error) {
	body := map[string]any{
		"keyword": keyword,
		"filter": map[string]any{
			"type": []int{2}, // 2 = 动画
		},
	}
	var resp struct {
		Data []struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			NameCN string `json:"name_cn"`
		} `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodPost, apiBase+"/v0/search/subjects?limit=5", token, body, &resp); err != nil {
		return 0, "", err
	}
	if len(resp.Data) == 0 {
		return 0, "", fmt.Errorf("未在 Bangumi 找到动画条目：%s", keyword)
	}
	best := resp.Data[0]
	name := strings.TrimSpace(best.NameCN)
	if name == "" {
		name = best.Name
	}
	return best.ID, name, nil
}

func (c *Client) findEpisodeID(ctx context.Context, token string, subjectID int64, epNum int) (int64, error) {
	q := url.Values{}
	q.Set("subject_id", fmt.Sprintf("%d", subjectID))
	q.Set("type", "0") // 0 = 本篇
	q.Set("limit", "100")
	if epNum > 100 {
		q.Set("offset", fmt.Sprintf("%d", ((epNum-1)/100)*100))
	}
	var resp struct {
		Data []struct {
			ID   int64   `json:"id"`
			Sort float64 `json:"sort"`
			Ep   float64 `json:"ep"`
		} `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodGet, apiBase+"/v0/episodes?"+q.Encode(), token, nil, &resp); err != nil {
		return 0, err
	}
	for _, ep := range resp.Data {
		if int(math.Round(ep.Ep)) == epNum || int(math.Round(ep.Sort)) == epNum {
			return ep.ID, nil
		}
	}
	return 0, fmt.Errorf("未在 Bangumi 找到第 %d 话", epNum)
}

func (c *Client) doJSON(ctx context.Context, method, endpoint, token string, payload any, out any) error {
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("User-Agent", "wushuo894/ani-kino (https://github.com/wushuo894/ani-kino)")
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("连接 Bangumi 失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errors.New("Bangumi Token 无效或已过期")
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("Bangumi 接口返回 HTTP %d", resp.StatusCode)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}
