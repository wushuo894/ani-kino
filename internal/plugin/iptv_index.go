package plugin

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	_ "modernc.org/sqlite"
)

const iptvIndexTTL = 5 * time.Minute
const iptvPageSize = 50

var iptvAttributes = regexp.MustCompile(`([\w-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// usesIPTVIndex keeps the native index scoped to the official playlist plugin.
func (a *SourceAdapter) usesIPTVIndex() bool {
	if a.manifest.ID != "ani-kino-plugin-iptv" || a.sourceType != "iptv" {
		return false
	}
	for _, permission := range a.manifest.Permissions {
		if strings.EqualFold(strings.TrimSpace(permission), "http") {
			return true
		}
	}
	return false
}

// openIPTVIndex streams an expired subscription into an atomic SQLite snapshot.
// Browsing queries only the index; the response body and channel list never accumulate in memory.
func (a *SourceAdapter) openIPTVIndex(ctx context.Context, src model.MediaSource, force bool) (*sql.DB, string, error) {
	a.playlistMu.Lock()
	defer a.playlistMu.Unlock()

	target, err := url.Parse(strings.TrimSpace(src.URL))
	if err != nil || target == nil || target.Host == "" || target.Scheme != "http" && target.Scheme != "https" {
		return nil, "", errors.New("请填写 HTTP 或 HTTPS 格式的 IPTV 订阅地址")
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%t", target.String(), src.ProxyURL, src.SkipTLSVerify)))
	key := hex.EncodeToString(digest[:])
	indexPath := url.URL{Scheme: "file", Path: filepath.Join(a.pluginDir, "playlist-index.sqlite"), RawQuery: "_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", indexPath.String())
	if err != nil {
		return nil, "", err
	}
	if err = initializeIPTVIndex(ctx, db); err != nil {
		db.Close()
		return nil, "", err
	}
	var importedAt int64
	err = db.QueryRowContext(ctx, `SELECT imported_at FROM iptv_imports WHERE playlist = ?`, key).Scan(&importedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		db.Close()
		return nil, "", err
	}
	if !force && time.Since(time.Unix(importedAt, 0)) < iptvIndexTTL {
		return db, key, nil
	}
	if importedAt != 0 && !force {
		// 过期后继续使用上一次完整索引，刷新失败也不会堵住媒体库浏览。
		now := time.Now()
		if now.After(a.playlistRefresh[key]) {
			if a.playlistRefresh == nil {
				a.playlistRefresh = make(map[string]time.Time)
			}
			a.playlistRefresh[key] = now.Add(time.Minute)
			go refreshIPTVIndex(indexPath.String(), src, target.String(), key)
		}
		return db, key, nil
	}
	if err := importIPTVPlaylist(ctx, db, src, target.String(), key); err != nil && importedAt == 0 {
		db.Close()
		return nil, "", err
	} else if err != nil && force {
		db.Close()
		return nil, "", err
	}
	return db, key, nil
}

// refreshIPTVIndex writes the next snapshot on a separate connection while views read the old one.
func refreshIPTVIndex(path string, src model.MediaSource, address, key string) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return
	}
	defer db.Close()
	_ = importIPTVPlaylist(ctx, db, src, address, key)
}

// initializeIPTVIndex creates separate channel and line tables, keeping paging independent of line counts.
func initializeIPTVIndex(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `
		PRAGMA journal_mode = WAL;
		CREATE TABLE IF NOT EXISTS iptv_imports (playlist TEXT PRIMARY KEY, imported_at INTEGER NOT NULL);
		CREATE TABLE IF NOT EXISTS iptv_channels (
			playlist TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL, category TEXT NOT NULL,
			logo TEXT NOT NULL, ordinal INTEGER NOT NULL, line_count INTEGER NOT NULL,
			PRIMARY KEY (playlist, id)
		);
		CREATE INDEX IF NOT EXISTS iptv_channels_group ON iptv_channels(playlist, category, ordinal);
		CREATE TABLE IF NOT EXISTS iptv_lines (
			playlist TEXT NOT NULL, channel TEXT NOT NULL, position INTEGER NOT NULL, address TEXT NOT NULL,
			referer TEXT NOT NULL, PRIMARY KEY (playlist, channel, position)
		);`)
	return err
}

// importIPTVPlaylist replaces the previous snapshot only after the whole import succeeds.
func importIPTVPlaylist(ctx context.Context, db *sql.DB, src model.MediaSource, address, key string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", model.UserAgent())
	client := &http.Client{Transport: netproxy.SharedTransport(src.ProxyURL, src.SkipTLSVerify), Timeout: 20 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("拉取直播源订阅失败：HTTP %d", response.StatusCode)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM iptv_lines WHERE playlist = ?", key); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM iptv_channels WHERE playlist = ?", key); err != nil {
		return err
	}
	var consumerCount int
	var writeErr error
	reader := &io.LimitedReader{R: response.Body, N: maxHTTPResponseBytes + 1}
	err = scanIPTVPlaylist(reader, func(name, group, logo, address, referer string) error {
		consumerCount++
		// 兼容原插件的频道 ID，已有收藏和续播记录仍可解析。
		sum := md5.Sum([]byte(group + "::" + name))
		id := "ch_" + hex.EncodeToString(sum[:6])
		var pos int
		writeErr = tx.QueryRowContext(ctx, `
			INSERT INTO iptv_channels VALUES (?, ?, ?, ?, ?, ?, 1)
			ON CONFLICT(playlist, id) DO UPDATE SET line_count = line_count + 1,
				logo = CASE WHEN logo = '' THEN excluded.logo ELSE logo END
			RETURNING line_count`, key, id, name, group, logo, consumerCount).Scan(&pos)
		if writeErr != nil {
			return writeErr
		}
		_, writeErr = tx.ExecContext(ctx, "INSERT INTO iptv_lines VALUES (?, ?, ?, ?, ?)", key, id, pos, address, referer)
		return writeErr
	})
	if err != nil {
		return err
	}
	if reader.N == 0 {
		return errors.New("直播源订阅超过 16 MiB")
	}
	if consumerCount == 0 {
		return errors.New("订阅内容中未解析到有效的直播频道")
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO iptv_imports VALUES (?, ?)", key, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// scanIPTVPlaylist emits one line at a time for both M3U and grouped TXT feeds.
func scanIPTVPlaylist(reader io.Reader, emitLine func(string, string, string, string, string) error) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	group := "默认频道"
	var name, logo, referer string
	var m3u bool
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		switch {
		case strings.HasPrefix(line, "#EXTM3U"):
			m3u = true
			continue
		case strings.HasPrefix(line, "#EXTINF"):
			m3u = true
			group, name, logo, referer = "默认频道", "", "", ""
			for _, attr := range iptvAttributes.FindAllStringSubmatch(line, -1) {
				value := strings.TrimSpace(attr[2] + attr[3])
				switch strings.ToLower(attr[1]) {
				case "group-title":
					if value != "" {
						group = value
					}
				case "tvg-logo":
					logo = value
				case "tvg-name":
					name = value
				}
			}
			if i := strings.LastIndexByte(line, ','); i >= 0 && strings.TrimSpace(line[i+1:]) != "" {
				name = strings.TrimSpace(line[i+1:])
			}
			continue
		case strings.HasPrefix(line, "#EXTVLCOPT:http-referrer="):
			referer = strings.TrimSpace(strings.TrimPrefix(line, "#EXTVLCOPT:http-referrer="))
			continue
		case line == "" || strings.HasPrefix(line, "#"):
			continue
		}
		address := line
		if !m3u {
			first, rest, ok := strings.Cut(line, ",")
			if !ok {
				continue
			}
			name, address = strings.TrimSpace(first), strings.TrimSpace(rest)
			if address == "#genre#" {
				group = name
				if group == "" {
					group = "默认频道"
				}
				continue
			}
		}
		if name == "" {
			name = "未命名频道"
		}
		parsed, err := url.Parse(address)
		if err == nil && parsed.Host != "" {
			switch parsed.Scheme {
			case "http", "https", "rtmp", "rtsp", "udp":
				if err := emitLine(name, group, logo, address, referer); err != nil {
					return err
				}
			}
		}
		if m3u {
			name, referer = "", ""
		}
	}
	return scanner.Err()
}

// queryIPTVItems selects only the requested channel page from the current snapshot.
func (a *SourceAdapter) queryIPTVItems(ctx context.Context, src model.MediaSource, group, keyword string, start, limit int, ascending, random bool) (model.MediaShelfPage, error) {
	db, key, err := a.openIPTVIndex(ctx, src, false)
	if err != nil {
		return model.MediaShelfPage{}, err
	}
	defer db.Close()
	return a.readIPTVPage(ctx, db, key, src, group, keyword, start, limit, ascending, random)
}

// readIPTVPage reuses the already-open snapshot for the homepage previews.
func (a *SourceAdapter) readIPTVPage(ctx context.Context, db *sql.DB, key string, src model.MediaSource, group, keyword string, start, limit int, ascending, random bool) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	where := "playlist = ?"
	args := []any{key}
	if group != "" {
		where += " AND category = ?"
		args = append(args, group)
	}
	if keyword != "" {
		where += " AND (instr(lower(name), lower(?)) > 0 OR instr(lower(category), lower(?)) > 0)"
		args = append(args, keyword, keyword)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM iptv_channels WHERE "+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	if limit == 0 {
		return out, nil
	}
	order := "ordinal DESC"
	if ascending {
		order = "ordinal ASC"
	}
	if random {
		order = "random()"
	}
	rows, err := db.QueryContext(ctx, "SELECT id, name, category, logo, line_count FROM iptv_channels WHERE "+where+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(args, limit, start)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanIPTVItem(src, rows)
		if err != nil {
			return out, err
		}
		a.normalizeItem(src, &item)
		out.Items = append(out.Items, item)
	}
	if start+len(out.Items) < out.Total {
		out.NextStart = start + len(out.Items)
	}
	return out, rows.Err()
}

// scanIPTVItem maps index rows to their existing media identity and poster.
func scanIPTVItem(src model.MediaSource, row interface{ Scan(...any) error }) (model.MediaItem, error) {
	item := model.MediaItem{SourceID: src.ID, SourceType: src.Type, MediaType: model.MediaMovie}
	if err := row.Scan(&item.ID, &item.Title, &item.LibraryID, &item.PosterURL, &item.EpisodeCount); err != nil {
		return item, err
	}
	item.BackdropURL = item.PosterURL
	item.Genres = []string{item.LibraryID}
	item.TotalEpisodes = item.EpisodeCount
	item.Plot = item.LibraryID + " · 直播频道"
	return item, nil
}

// listIPTVShelves loads group summaries and only the visible preview for each group.
func (a *SourceAdapter) listIPTVShelves(ctx context.Context, src model.MediaSource) ([]model.MediaShelf, error) {
	db, key, err := a.openIPTVIndex(ctx, src, false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT category, count(*) FROM iptv_channels
		WHERE playlist = ? GROUP BY category ORDER BY min(ordinal)`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.MediaShelf, 0)
	for rows.Next() {
		shelf := model.MediaShelf{SourceID: src.ID, SourceType: src.Type, NativePaging: true, NativeRandom: true, NativeKeyword: true}
		if err := rows.Scan(&shelf.Title, &shelf.TotalCount); err != nil {
			return nil, err
		}
		shelf.ID = shelf.Title
		page, err := a.readIPTVPage(ctx, db, key, src, shelf.ID, "", 0, 24, true, false)
		if err != nil {
			return nil, err
		}
		shelf.Items = page.Items
		out = append(out, shelf)
	}
	return out, rows.Err()
}

// getIPTVPlayDetail loads only the lines belonging to the selected channel.
func (a *SourceAdapter) getIPTVPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	db, key, err := a.openIPTVIndex(ctx, src, false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	item, err := scanIPTVItem(src, db.QueryRowContext(ctx, "SELECT id, name, category, logo, line_count FROM iptv_channels WHERE playlist = ? AND id = ?", key, itemID))
	if err != nil {
		return nil, err
	}
	a.normalizeItem(src, &item)
	rows, err := db.QueryContext(ctx, "SELECT position, address FROM iptv_lines WHERE playlist = ? AND channel = ? ORDER BY position", key, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &model.PlayDetail{Item: item}
	for rows.Next() {
		var index int
		var address string
		if err := rows.Scan(&index, &address); err != nil {
			return nil, err
		}
		title := item.Title
		if item.EpisodeCount > 1 {
			title = fmt.Sprintf("%s · 线路 %d", title, index)
		}
		episode := model.EpisodeItem{
			ID: fmt.Sprintf("%s_l%d", item.ID, index), ItemID: item.ID, Season: 1, SeasonTitle: item.LibraryID,
			Episode: float64(index), EpisodeTitle: title, ThumbURL: item.PosterURL, StreamURL: address,
			VersionLabel: fmt.Sprintf("线路 %d", index),
		}
		out.Episodes = append(out.Episodes, episode)
	}
	if len(out.Episodes) > 0 {
		out.LastEpisodeID = out.Episodes[0].ID
	}
	return out, rows.Err()
}

// resolveIPTVStream looks up one selected line and preserves its optional Referer header.
func (a *SourceAdapter) resolveIPTVStream(ctx context.Context, src model.MediaSource, itemID, episodeID string) (*model.ResolvedStream, error) {
	db, key, err := a.openIPTVIndex(ctx, src, false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	out := &model.ResolvedStream{Headers: map[string]string{}}
	var referer string
	err = db.QueryRowContext(ctx, `SELECT address, referer FROM iptv_lines WHERE playlist = ? AND channel = ?
		ORDER BY (channel || '_l' || position = ?) DESC, position LIMIT 1`, key, itemID, episodeID).Scan(&out.URL, &referer)
	if err != nil {
		return nil, err
	}
	if referer == "" {
		referer = strings.TrimSpace(src.Extra["referer"])
	}
	if referer != "" {
		out.Headers["Referer"] = referer
	}
	return out, nil
}
