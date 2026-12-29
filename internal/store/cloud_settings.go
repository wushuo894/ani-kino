package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

// CloudSettingsEdits 记录各组设置尚未上传的编辑版本。
type CloudSettingsEdits struct {
	Theme string
	Proxy string
}

func (e CloudSettingsEdits) versions() map[string]string {
	return map[string]string{"theme": e.Theme, "proxy": e.Proxy}
}

// SaveSettingsWithCloudEdits 将设置及待上传标记在同一个事务内写入。
func (s *Store) SaveSettingsWithCloudEdits(cfg model.AppSettings, target string, edits CloudSettingsEdits) error {
	if target == "" || edits == (CloudSettingsEdits{}) {
		return s.SaveSettings(cfg)
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	if err := writeSettings(q, cfg); err != nil {
		return err
	}
	for group, revision := range edits.versions() {
		if revision != "" {
			if err := q.UpsertAppKV(ctx, dbgen.UpsertAppKVParams{Key: "sync_settings:" + target + ":" + group, Value: revision}); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// CloudSettingsEdits 读取该目标尚未确认上传的编辑。
func (s *Store) CloudSettingsEdits(target string) (CloudSettingsEdits, error) {
	ctx := context.Background()
	var result CloudSettingsEdits
	for group, dest := range map[string]*string{"theme": &result.Theme, "proxy": &result.Proxy} {
		value, err := s.q.GetAppKV(ctx, "sync_settings:"+target+":"+group)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
		*dest = value
	}
	return result, nil
}

// ConfirmCloudSettingsEdits 只确认本次上传时看到的版本。
func (s *Store) ConfirmCloudSettingsEdits(target string, edits CloudSettingsEdits) error {
	for group, revision := range edits.versions() {
		if revision != "" {
			if _, err := s.db.Exec("DELETE FROM app_kv WHERE key=? AND value=?", "sync_settings:"+target+":"+group, revision); err != nil {
				return err
			}
		}
	}
	return nil
}
