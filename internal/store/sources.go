package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

type sourceAuthPayload struct {
	Username             string             `json:"username,omitempty"`
	Password             string             `json:"password,omitempty"`
	APIKey               string             `json:"apiKey,omitempty"`
	Token                string             `json:"token,omitempty"`
	UserID               string             `json:"userId,omitempty"`
	AvatarTag            string             `json:"avatarTag,omitempty"`
	PlexAvatarURL        string             `json:"plexAvatarUrl,omitempty"`
	SkipTLSVerify        bool               `json:"skipTlsVerify,omitempty"`
	ProxyURL             string             `json:"proxyUrl,omitempty"`
	ScrapeEnabled        *bool              `json:"scrapeEnabled,omitempty"`
	ScrapeProviders      []string           `json:"scrapeProviders,omitempty"`
	ScrapeLanguage       string             `json:"scrapeLanguage,omitempty"`
	ScrapeThreads        int                `json:"scrapeThreads,omitempty"`
	ScrapeDelayMs        int                `json:"scrapeDelayMs,omitempty"`
	ScrapeSkipExisting   *bool              `json:"scrapeSkipExisting,omitempty"`
	ScrapeWriteNFO       bool               `json:"scrapeWriteNfo,omitempty"`
	ScrapeDownloadImages bool               `json:"scrapeDownloadImages,omitempty"`
	ScrapeMaxBackdrops   int                `json:"scrapeMaxBackdrops,omitempty"`
	LocalPathTypes       map[string]string  `json:"localPathTypes,omitempty"`
	Hidden               bool               `json:"hidden,omitempty"`
	Lines                []model.SourceLine `json:"lines,omitempty"`
	ActiveLineID         string             `json:"activeLineId,omitempty"`
	AutoFailover         bool               `json:"autoFailover,omitempty"`
	Extra                map[string]string  `json:"extra,omitempty"`
}

// NormalizeSourceLines 清理线路配置并保留有效的激活线路。
func NormalizeSourceLines(raw []model.SourceLine, activeID string) ([]model.SourceLine, string) {
	if len(raw) == 0 {
		return nil, ""
	}
	act := strings.TrimSpace(activeID)
	out := make([]model.SourceLine, 0, len(raw))
	seenID := make(map[string]struct{}, len(raw))
	seenURL := make(map[string]string, len(raw)) // 归一化 URL → 保留的线路 ID
	for i, l := range raw {
		u := strings.TrimRight(strings.TrimSpace(l.URL), "/")
		if u == "" {
			continue
		}
		urlKey := u
		if parsed, err := url.Parse(u); err == nil && parsed.Host != "" {
			parsed.Scheme = strings.ToLower(parsed.Scheme)
			parsed.Host = strings.ToLower(parsed.Host)
			urlKey = parsed.String()
		}
		if keptID, dupURL := seenURL[urlKey]; dupURL {
			// 若被去重的重复项恰好是当前激活线路，则把激活态迁移到保留的那条线路
			if strings.TrimSpace(l.ID) == act && act != "" {
				act = keptID
			}
			continue
		}
		id := strings.TrimSpace(l.ID)
		if id == "" {
			id = fmt.Sprintf("line-%d", i+1)
		}
		for suffix := i + 1; ; suffix++ {
			if _, dup := seenID[id]; !dup {
				break
			}
			id = fmt.Sprintf("%s-%d", id, suffix)
		}
		seenID[id] = struct{}{}
		seenURL[urlKey] = id
		name := strings.TrimSpace(l.Name)
		if name == "" {
			name = fmt.Sprintf("线路 %d", len(out)+1)
		}
		out = append(out, model.SourceLine{
			ID:            id,
			Name:          name,
			URL:           u,
			ProxyURL:      strings.TrimSpace(l.ProxyURL),
			SkipTLSVerify: l.SkipTLSVerify,
		})
	}
	if len(out) == 0 {
		return nil, ""
	}
	matched := false
	for _, l := range out {
		if l.ID == act {
			matched = true
			break
		}
	}
	if !matched {
		act = out[0].ID
	}
	return out, act
}

func normalizeScrapeProviders(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, id := range raw {
		v := strings.TrimSpace(id)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeLocalPathTypes(paths []string, raw map[string]string) map[string]string {
	if len(raw) == 0 || len(paths) == 0 {
		return nil
	}
	allowed := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		allowed[p] = struct{}{}
	}
	out := make(map[string]string)
	for p, mt := range raw {
		if _, ok := allowed[p]; !ok {
			continue
		}
		if mt == model.MediaMovie || mt == model.MediaSeries {
			out[p] = mt
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Store) decodeSourceExtras(src *model.MediaSource, authCipher, pathsJSON string) error {
	src.LocalPaths = []string{}
	src.ScrapeEnabled = true
	src.ScrapeSkipExisting = true
	if pathsJSON != "" {
		_ = json.Unmarshal([]byte(pathsJSON), &src.LocalPaths)
	}
	if authCipher != "" && s.box != nil {
		plain, err := s.box.Decrypt(authCipher)
		if err == nil && plain != "" {
			var auth sourceAuthPayload
			if json.Unmarshal([]byte(plain), &auth) == nil {
				src.Username = auth.Username
				src.Password = auth.Password
				src.APIKey = auth.APIKey
				src.Token = auth.Token
				src.UserID = auth.UserID
				src.AvatarTag = auth.AvatarTag
				src.PlexAvatarURL = auth.PlexAvatarURL
				src.SkipTLSVerify = auth.SkipTLSVerify
				src.ProxyURL = auth.ProxyURL
				if auth.ScrapeEnabled != nil {
					src.ScrapeEnabled = *auth.ScrapeEnabled
				}
				if len(auth.ScrapeProviders) > 0 {
					src.ScrapeProviders = append([]string(nil), auth.ScrapeProviders...)
				}
				src.ScrapeLanguage = auth.ScrapeLanguage
				src.ScrapeThreads = auth.ScrapeThreads
				src.ScrapeDelayMs = auth.ScrapeDelayMs
				if auth.ScrapeSkipExisting != nil {
					src.ScrapeSkipExisting = *auth.ScrapeSkipExisting
				}
				src.ScrapeWriteNFO = auth.ScrapeWriteNFO
				src.ScrapeDownloadImages = auth.ScrapeDownloadImages
				src.ScrapeMaxBackdrops = auth.ScrapeMaxBackdrops
				src.Hidden = auth.Hidden
				if model.SupportsSourceLines(src.Type) {
					src.Lines, src.ActiveLineID = NormalizeSourceLines(auth.Lines, auth.ActiveLineID)
					src.AutoFailover = auth.AutoFailover && len(src.Lines) > 1
				}
				if len(auth.Extra) > 0 {
					extraCopy := make(map[string]string, len(auth.Extra))
					for k, v := range auth.Extra {
						extraCopy[k] = v
					}
					src.Extra = extraCopy
				}
				if len(auth.LocalPathTypes) > 0 {
					cleaned := make(map[string]string, len(auth.LocalPathTypes))
					for k, v := range auth.LocalPathTypes {
						if v == model.MediaMovie || v == model.MediaSeries {
							cleaned[k] = v
						}
					}
					if len(cleaned) > 0 {
						src.LocalPathTypes = cleaned
					}
				}
			}
		}
	}
	return nil
}

// ListSources 返回全部播放源列表（按排序权重与创建时间排列）。
func (s *Store) ListSources() ([]model.MediaSource, error) {
	return s.ListSourcesContext(context.Background())
}

// ListSourcesContext 支持中断搜索开始时的来源加载。
func (s *Store) ListSourcesContext(ctx context.Context) ([]model.MediaSource, error) {
	rows, err := s.rq.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]model.MediaSource, 0, len(rows))
	for _, r := range rows {
		src := model.MediaSource{
			ID:        r.ID,
			Name:      r.Name,
			Type:      r.Type,
			URL:       r.Url,
			SortOrder: int(r.SortOrder),
			CreatedAt: r.CreatedAt,
			UpdatedAt: r.UpdatedAt,
			ItemCount: int(r.ItemCount),
			Online:    r.Type == model.SourceLocal || r.Type == model.SourceWebDAV || r.Type == model.SourceOpenList || r.Type == model.SourceSMB || r.Type == model.SourceNFS,
		}
		if err := s.decodeSourceExtras(&src, r.AuthJson, r.LocalPathsJson); err != nil {
			return nil, err
		}
		list = append(list, src)
	}
	return list, nil
}

// GetSource 按 ID 读取单个播放源。
func (s *Store) GetSource(id string) (*model.MediaSource, error) {
	return s.GetSourceContext(context.Background(), id)
}

// GetSourceContext 将请求取消信号传入连接池和播放源查询。
func (s *Store) GetSourceContext(ctx context.Context, id string) (*model.MediaSource, error) {
	r, err := s.rq.GetSource(ctx, id)
	if err != nil {
		return nil, err
	}
	src := model.MediaSource{
		ID:        r.ID,
		Name:      r.Name,
		Type:      r.Type,
		URL:       r.Url,
		SortOrder: int(r.SortOrder),
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
		ItemCount: int(r.ItemCount),
		Online:    r.Type == model.SourceLocal || r.Type == model.SourceWebDAV || r.Type == model.SourceOpenList || r.Type == model.SourceSMB || r.Type == model.SourceNFS,
	}
	if err := s.decodeSourceExtras(&src, r.AuthJson, r.LocalPathsJson); err != nil {
		return nil, err
	}
	return &src, nil
}

// SaveSource 新增或更新播放源。
func (s *Store) SaveSource(src model.MediaSource) error {
	_, err := s.saveSource(src, sourceWrite{edited: true})
	return err
}

// SaveSourceLine 只改变本机使用的入口，避免切线将整个播放源标记为待覆盖的编辑。
func (s *Store) SaveSourceLine(src model.MediaSource) error {
	_, err := s.saveSource(src, sourceWrite{})
	return err
}

// sourceParams 在取得写事务前完成加密与默认排序计算，云端导入保留原始更新时间。
func (s *Store) sourceParams(src model.MediaSource, remote bool) (dbgen.UpsertSourceParams, error) {
	now := time.Now().UnixMilli()
	if src.CreatedAt == 0 {
		src.CreatedAt = now
		// 新建播放源默认排在末尾，避免插队到已手动排序的播放源之前
		if src.SortOrder == 0 {
			var maxOrder int64
			_ = s.readDB.QueryRowContext(context.Background(), `SELECT COALESCE(MAX(sort_order), 0) FROM media_sources`).Scan(&maxOrder)
			src.SortOrder = int(maxOrder) + 10
		}
	}
	if !remote || src.UpdatedAt == 0 {
		src.UpdatedAt = now
	}
	if src.LocalPaths == nil {
		src.LocalPaths = []string{}
	}
	if model.SupportsSourceLines(src.Type) {
		src.Lines, src.ActiveLineID = NormalizeSourceLines(src.Lines, src.ActiveLineID)
	} else {
		src.Lines, src.ActiveLineID = nil, ""
	}
	src.AutoFailover = src.AutoFailover && len(src.Lines) > 1
	if len(src.Lines) > 0 {
		for _, l := range src.Lines {
			if l.ID == src.ActiveLineID {
				src.URL = l.URL
				break
			}
		}
	}

	pathsBytes, err := json.Marshal(src.LocalPaths)
	if err != nil {
		return dbgen.UpsertSourceParams{}, err
	}
	scrapeEnabled := src.ScrapeEnabled
	skipExisting := src.ScrapeSkipExisting
	authBytes, err := json.Marshal(sourceAuthPayload{
		Username:             src.Username,
		Password:             src.Password,
		APIKey:               src.APIKey,
		Token:                src.Token,
		UserID:               src.UserID,
		AvatarTag:            src.AvatarTag,
		PlexAvatarURL:        src.PlexAvatarURL,
		SkipTLSVerify:        src.SkipTLSVerify,
		ProxyURL:             src.ProxyURL,
		ScrapeEnabled:        &scrapeEnabled,
		ScrapeProviders:      normalizeScrapeProviders(src.ScrapeProviders),
		ScrapeLanguage:       strings.TrimSpace(src.ScrapeLanguage),
		ScrapeThreads:        src.ScrapeThreads,
		ScrapeDelayMs:        src.ScrapeDelayMs,
		ScrapeSkipExisting:   &skipExisting,
		ScrapeWriteNFO:       src.ScrapeWriteNFO,
		ScrapeDownloadImages: src.ScrapeDownloadImages,
		ScrapeMaxBackdrops:   src.ScrapeMaxBackdrops,
		LocalPathTypes:       normalizeLocalPathTypes(src.LocalPaths, src.LocalPathTypes),
		Hidden:               src.Hidden,
		Lines:                src.Lines,
		ActiveLineID:         src.ActiveLineID,
		AutoFailover:         src.AutoFailover,
		Extra:                src.Extra,
	})
	if err != nil {
		return dbgen.UpsertSourceParams{}, err
	}
	authCipher := ""
	if s.box != nil {
		authCipher, err = s.box.Encrypt(string(authBytes))
		if err != nil {
			return dbgen.UpsertSourceParams{}, err
		}
	}

	return dbgen.UpsertSourceParams{
		ID:             src.ID,
		Name:           src.Name,
		Type:           src.Type,
		Url:            src.URL,
		AuthJson:       authCipher,
		LocalPathsJson: string(pathsBytes),
		SortOrder:      int64(src.SortOrder),
		CreatedAt:      src.CreatedAt,
		UpdatedAt:      src.UpdatedAt,
	}, nil
}

// ReorderSources 按指定 ID 顺序批量更新播放源排序权重（未包含的隐藏源按原序顺延在后）。
func (s *Store) ReorderSources(sourceIDs []string) error {
	ctx := context.Background()
	existing, err := s.ListSources()
	if err != nil {
		return err
	}
	if len(existing) == 0 {
		return nil
	}

	known := make(map[string]struct{}, len(existing))
	for _, src := range existing {
		known[src.ID] = struct{}{}
	}

	ordered := make([]string, 0, len(existing))
	seen := make(map[string]struct{}, len(existing))
	for _, raw := range sourceIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := known[id]; !ok {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ordered = append(ordered, id)
	}
	// 保留未出现在传入列表中的源（如隐私模式下未解锁的隐藏源）
	for _, src := range existing {
		if _, ok := seen[src.ID]; !ok {
			ordered = append(ordered, src.ID)
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now().UnixMilli()
	for idx, id := range ordered {
		if result, err := tx.ExecContext(
			ctx,
			`UPDATE media_sources SET sort_order = ?, updated_at = ? WHERE id = ? AND sort_order != ?`,
			(idx+1)*10, now, id, (idx+1)*10,
		); err != nil {
			return err
		} else if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n > 0 {
			if err := markSourceEdit(ctx, tx, id); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.sourceVersion.Add(1)
	return nil
}

// DeleteSource 在事务内删除播放源及其关联的观看历史、收藏、已看标记与本地媒体索引，避免残留失效记录。
func (s *Store) DeleteSource(id string) error {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	qtx := s.q.WithTx(tx)

	// 主动删除一定晚于已看到的恢复版本，即使本机时钟偏慢。
	var srcType string
	var restored int64
	if err := tx.QueryRowContext(ctx, `SELECT type, COALESCE(restored_at, 0) FROM media_sources
		LEFT JOIN source_sync_state ON source_id = id WHERE id = ?`, id).Scan(&srcType, &restored); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	if err := qtx.ClearWatchHistoryBySource(ctx, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM favorites WHERE source_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM played_items WHERE source_id = ?`, id); err != nil {
		return err
	}
	if err := qtx.DeleteSource(ctx, id); err != nil {
		return err
	}
	// 非本地播放源记录删除墓碑，供云同步向其他设备传播删除并防止旧快照复活。
	if srcType != "" && srcType != model.SourceLocal {
		if err := recordSourceDeletionTx(ctx, tx, id, max(time.Now().UnixMilli(), restored+1)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.sourceVersion.Add(1)
	return nil
}
