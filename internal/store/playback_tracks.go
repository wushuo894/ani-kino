package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/wushuo894/ani-kino/internal/model"
)

const createPlaybackTracksSQL = `CREATE TABLE IF NOT EXISTS playback_tracks (
	source_id TEXT NOT NULL REFERENCES media_sources(id) ON DELETE CASCADE,
	item_id TEXT NOT NULL,
	episode_id TEXT NOT NULL,
	file_size INTEGER NOT NULL DEFAULT 0,
	last_modify INTEGER NOT NULL DEFAULT 0,
	audio_choice TEXT NOT NULL DEFAULT '',
	subtitle_choice TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (source_id, item_id, episode_id)
);`

// GetPlaybackTrackSelection 只读取同一版本的记忆；可识别的文件更换会恢复默认选轨。
func (s *Store) GetPlaybackTrackSelection(version model.PlaybackTrackVersion) (*model.PlaybackTrackSelection, error) {
	var audio, subtitle string
	err := s.readDB.QueryRow(`SELECT audio_choice, subtitle_choice FROM playback_tracks
		WHERE source_id = ? AND item_id = ? AND episode_id = ?
		AND (file_size = 0 OR ? = 0 OR file_size = ?)
		AND (last_modify = 0 OR ? = 0 OR last_modify = ?)`,
		version.SourceID, version.ItemID, version.EpisodeID,
		version.FileSize, version.FileSize, version.LastModify, version.LastModify).Scan(&audio, &subtitle)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sel := &model.PlaybackTrackSelection{EpisodeID: version.EpisodeID}
	if audio != "" {
		if err := json.Unmarshal([]byte(audio), &sel.Audio); err != nil {
			return nil, err
		}
	}
	if subtitle != "" {
		if err := json.Unmarshal([]byte(subtitle), &sel.Subtitle); err != nil {
			return nil, err
		}
		sel.SubtitlesOff = sel.Subtitle == nil
	}
	return sel, nil
}

// SavePlaybackTrackChoice 原子更新一种轨道，nil 字幕表示手动关闭字幕。
func (s *Store) SavePlaybackTrackChoice(version model.PlaybackTrackVersion, kind string, choice *model.PlaybackTrackChoice) error {
	if version.SourceID == "" || version.ItemID == "" || version.EpisodeID == "" {
		return errors.New("缺少作品或视频版本标识")
	}
	var audio, subtitle string
	selected, err := json.Marshal(choice)
	if err != nil {
		return err
	}
	switch {
	case kind == "audio" && choice != nil && choice.Track.Type == kind:
		audio = string(selected)
	case kind == "subtitle" && (choice == nil || choice.Track.Type == kind):
		subtitle = string(selected)
	default:
		return errors.New("无效的轨道选择")
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 文件已更换时，同一事务内清理旧记录后再写入新选择。
	if _, err := tx.Exec(`DELETE FROM playback_tracks WHERE source_id = ? AND item_id = ? AND episode_id = ?
		AND ((file_size > 0 AND ? > 0 AND file_size != ?) OR (last_modify > 0 AND ? > 0 AND last_modify != ?))`,
		version.SourceID, version.ItemID, version.EpisodeID,
		version.FileSize, version.FileSize, version.LastModify, version.LastModify); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO playback_tracks
		(source_id, item_id, episode_id, file_size, last_modify, audio_choice, subtitle_choice)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(source_id, item_id, episode_id) DO UPDATE SET
		file_size = COALESCE(NULLIF(excluded.file_size, 0), playback_tracks.file_size),
		last_modify = COALESCE(NULLIF(excluded.last_modify, 0), playback_tracks.last_modify),
		audio_choice = COALESCE(NULLIF(excluded.audio_choice, ''), playback_tracks.audio_choice),
		subtitle_choice = COALESCE(NULLIF(excluded.subtitle_choice, ''), playback_tracks.subtitle_choice)`,
		version.SourceID, version.ItemID, version.EpisodeID, version.FileSize, version.LastModify,
		audio, subtitle); err != nil {
		return err
	}
	return tx.Commit()
}
