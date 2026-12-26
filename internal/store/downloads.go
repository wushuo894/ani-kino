package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// UpsertDownloadTask 新增或更新单条持久化下载任务记录。
func (s *Store) UpsertDownloadTask(task model.DownloadTask) error {
	now := time.Now().UnixMilli()
	if task.CreatedAt == 0 {
		task.CreatedAt = now
	}
	task.UpdatedAt = now
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO download_tasks (
			id, source_id, source_name, source_type, item_id, episode_id,
			media_type, title, original_title, year, episode_title, season, episode,
			poster_url, version_label, video_resolution, video_range,
			save_path, temp_path, total_bytes, downloaded_bytes, status, error_msg,
			created_at, updated_at
		) VALUES (
			?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?, ?, ?,
			?, ?
		)
		ON CONFLICT(id) DO UPDATE SET
			source_name = excluded.source_name,
			source_type = excluded.source_type,
			title = excluded.title,
			original_title = excluded.original_title,
			year = excluded.year,
			episode_title = excluded.episode_title,
			season = excluded.season,
			episode = excluded.episode,
			poster_url = excluded.poster_url,
			version_label = excluded.version_label,
			video_resolution = excluded.video_resolution,
			video_range = excluded.video_range,
			save_path = excluded.save_path,
			temp_path = excluded.temp_path,
			total_bytes = excluded.total_bytes,
			downloaded_bytes = excluded.downloaded_bytes,
			status = excluded.status,
			error_msg = excluded.error_msg,
			updated_at = excluded.updated_at
	`,
		task.ID, task.SourceID, task.SourceName, task.SourceType, task.ItemID, task.EpisodeID,
		task.MediaType, task.Title, task.OriginalTitle, task.Year, task.EpisodeTitle, task.Season, task.Episode,
		task.PosterURL, task.VersionLabel, task.VideoResolution, task.VideoRange,
		task.SavePath, task.TempPath, task.TotalBytes, task.DownloadedBytes, task.Status, task.ErrorMsg,
		task.CreatedAt, task.UpdatedAt,
	)
	return err
}

func scanDownloadTask(scanner interface{ Scan(...any) error }) (model.DownloadTask, error) {
	var t model.DownloadTask
	err := scanner.Scan(
		&t.ID, &t.SourceID, &t.SourceName, &t.SourceType, &t.ItemID, &t.EpisodeID,
		&t.MediaType, &t.Title, &t.OriginalTitle, &t.Year, &t.EpisodeTitle, &t.Season, &t.Episode,
		&t.PosterURL, &t.VersionLabel, &t.VideoResolution, &t.VideoRange,
		&t.SavePath, &t.TempPath, &t.TotalBytes, &t.DownloadedBytes, &t.Status, &t.ErrorMsg,
		&t.CreatedAt, &t.UpdatedAt,
	)
	return t, err
}

const downloadTaskColumns = `
	id, source_id, source_name, source_type, item_id, episode_id,
	media_type, title, original_title, year, episode_title, season, episode,
	poster_url, version_label, video_resolution, video_range,
	save_path, temp_path, total_bytes, downloaded_bytes, status, error_msg,
	created_at, updated_at
`

// ListDownloadTasks 返回全部持久化下载任务（按创建时间倒序）。
func (s *Store) ListDownloadTasks() ([]model.DownloadTask, error) {
	rows, err := s.db.QueryContext(context.Background(),
		`SELECT `+downloadTaskColumns+` FROM download_tasks ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.DownloadTask, 0)
	for rows.Next() {
		t, err := scanDownloadTask(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

// GetDownloadTask 按 ID 读取单条下载任务。
func (s *Store) GetDownloadTask(id string) (*model.DownloadTask, error) {
	row := s.db.QueryRowContext(context.Background(),
		`SELECT `+downloadTaskColumns+` FROM download_tasks WHERE id = ?`, id,
	)
	t, err := scanDownloadTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// DeleteDownloadTask 删除单条下载任务记录。
func (s *Store) DeleteDownloadTask(id string) error {
	_, err := s.db.ExecContext(context.Background(), `DELETE FROM download_tasks WHERE id = ?`, id)
	return err
}

// PauseActiveDownloadTasksOnStartup 启动时将上次未完成的 downloading/queued 任务置为 paused，待用户手动续传。
func (s *Store) PauseActiveDownloadTasksOnStartup() error {
	_, err := s.db.ExecContext(context.Background(),
		`UPDATE download_tasks SET status = ?, updated_at = ? WHERE status IN (?, ?)`,
		model.DownloadStatusPaused, time.Now().UnixMilli(),
		model.DownloadStatusDownloading, model.DownloadStatusQueued,
	)
	return err
}
