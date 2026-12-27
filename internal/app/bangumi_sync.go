package app

import (
	"context"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestBangumiToken 验证 Bangumi Personal Access Token 并返回用户信息。
func (a *App) TestBangumiToken(token string) (*model.BangumiUser, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return a.bangumi.GetMe(ctx, token)
}

// effectiveBangumiToken 返回生效的 Bangumi Token：优先使用全局设置，留空时自动回退复用 Bangumi 刮削插件配置。
func (a *App) effectiveBangumiToken(cfg model.AppSettings) string {
	if tok := strings.TrimSpace(cfg.BangumiToken); tok != "" {
		return tok
	}
	if a.plugins != nil {
		if pcfg, err := a.plugins.GetPluginConfig("ani-kino-plugin-bangumi"); err == nil {
			if tok := strings.TrimSpace(pcfg["accessToken"]); tok != "" {
				return tok
			}
		}
	}
	return ""
}

// SyncBangumiEpisode 手动将指定番剧的某一集同步到 Bangumi 标记为「看过」。
func (a *App) SyncBangumiEpisode(title, originalTitle string, episode float64) (string, error) {
	cfg, err := a.GetSettings()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return a.bangumi.SyncEpisodeWatched(ctx, a.effectiveBangumiToken(cfg), title, originalTitle, episode)
}
