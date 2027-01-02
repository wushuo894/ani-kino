package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

// GetSettings 读取全局应用设置。
func (s *Store) GetSettings() (model.AppSettings, error) {
	cfg := model.DefaultSettings()
	raw, err := s.rq.GetAppKV(context.Background(), "settings")
	if errors.Is(err, sql.ErrNoRows) {
		cfg.HomeHiddenMediaShelves = []string{}
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	_ = json.Unmarshal([]byte(raw), &cfg)
	normalizeStoredSettings(&cfg)
	return cfg, nil
}

// normalizeStoredSettings 统一处理本机读取、备份恢复和云同步写入的正式版设置。
func normalizeStoredSettings(cfg *model.AppSettings) {
	// 旧版首页隐藏同时控制两处展位；显式空列表仍代表全部展示。
	if cfg.HomeHiddenMediaShelves == nil {
		cfg.HomeHiddenMediaShelves = append([]string{}, cfg.HomeHiddenShelves...)
	}
	if cfg.HomeShelfOrder == nil {
		cfg.HomeShelfOrder = []string{}
	}
	if cfg.HomeHiddenShelves == nil {
		cfg.HomeHiddenShelves = []string{}
	}
	if cfg.HistoryHiddenShelves == nil {
		cfg.HistoryHiddenShelves = []string{}
	}
	if cfg.ContinueHiddenShelves == nil {
		cfg.ContinueHiddenShelves = []string{}
	}
	if cfg.SearchHiddenShelves == nil {
		cfg.SearchHiddenShelves = []string{}
	}
	if cfg.RelatedHiddenShelves == nil {
		cfg.RelatedHiddenShelves = []string{}
	}
	if cfg.HeroExcludedShelves == nil {
		cfg.HeroExcludedShelves = []string{}
	}
	cfg.PlaybackEngine = model.NormalizePlaybackEngine(cfg.PlaybackEngine)
	// 渲染器依赖本机图形能力，旧配置和未知值都按自动模式处理。
	if cfg.DanmakuRenderer != "webgl2" && cfg.DanmakuRenderer != "canvas2d" {
		cfg.DanmakuRenderer = "auto"
	}
	cfg.HDRMode = model.NormalizeHDRMode(cfg.HDRMode)
}

// SaveSettings 持久化全局应用设置。
func (s *Store) SaveSettings(cfg model.AppSettings) error {
	return writeSettings(s.q, cfg)
}

// writeSettings 统一普通保存与云同步待上传标记事务中的设置写入。
func writeSettings(q *dbgen.Queries, cfg model.AppSettings) error {
	normalizeStoredSettings(&cfg)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return q.UpsertAppKV(context.Background(), dbgen.UpsertAppKVParams{
		Key:       "settings",
		Value:     string(raw),
		UpdatedAt: time.Now().UnixMilli(),
	})
}

const donatePromptKVKey = "donate_prompt_state"

// GetDonatePromptState 读取捐赠提示频控与累计观影里程碑状态。
func (s *Store) GetDonatePromptState() (model.DonatePromptState, error) {
	var st model.DonatePromptState
	raw, err := s.rq.GetAppKV(context.Background(), donatePromptKVKey)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	_ = json.Unmarshal([]byte(raw), &st)
	return st, nil
}

// SaveDonatePromptState 持久化捐赠提示频控状态。
func (s *Store) SaveDonatePromptState(st model.DonatePromptState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return s.q.UpsertAppKV(context.Background(), dbgen.UpsertAppKVParams{
		Key:       donatePromptKVKey,
		Value:     string(raw),
		UpdatedAt: time.Now().UnixMilli(),
	})
}

const privacyPinHashKVKey = "privacy_pin_hash"

// GetPrivacyPinHash 读取隐私锁 PIN 码的加盐哈希值；未设置时返回空字符串。
func (s *Store) GetPrivacyPinHash() (string, error) {
	raw, err := s.rq.GetAppKV(context.Background(), privacyPinHashKVKey)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(raw), nil
}

// SetPrivacyPinHash 持久化隐私锁 PIN 码哈希；传空字符串表示关闭隐私锁。
func (s *Store) SetPrivacyPinHash(hash string) error {
	return s.q.UpsertAppKV(context.Background(), dbgen.UpsertAppKVParams{
		Key:       privacyPinHashKVKey,
		Value:     strings.TrimSpace(hash),
		UpdatedAt: time.Now().UnixMilli(),
	})
}

// IncrementCompletedEpisodes 累计记录完整看完一集（供克制型观影里程碑捐赠提示使用）。
func (s *Store) IncrementCompletedEpisodes() (model.DonatePromptState, error) {
	st, err := s.GetDonatePromptState()
	if err != nil {
		return st, err
	}
	st.CompletedEpisodes++
	if err := s.SaveDonatePromptState(st); err != nil {
		return st, err
	}
	return st, nil
}
