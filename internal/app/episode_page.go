package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

type pagedEpisodeSource interface {
	HasCapability(string) bool
	GetEpisodePage(context.Context, model.MediaSource, string, int) (model.EpisodePage, error)
	GetEpisodeByID(context.Context, model.MediaSource, string, string, string) (model.EpisodeItem, error)
}

// episodePager returns the provider only when it implements both page browsing and direct resume.
func (a *App) episodePager(sourceType string) pagedEpisodeSource {
	provider, err := a.registry.Get(sourceType)
	if err != nil {
		return nil
	}
	if pager, ok := provider.(pagedEpisodeSource); ok && pager.HasCapability("episodePaging") {
		return pager
	}
	return nil
}

// GetEpisodePage loads one batch while keeping playback progress on the saved episode.
func (a *App) GetEpisodePage(sourceID, itemID string, start int) (model.EpisodePage, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return model.EpisodePage{}, err
	}
	if src == nil || !a.isSourceVisible(*src) || itemID == "" || start < 0 {
		return model.EpisodePage{}, errors.New("当前作品无法读取分集")
	}
	pager := a.episodePager(src.Type)
	if pager == nil {
		return model.EpisodePage{}, errors.New("当前播放源不支持分集分页")
	}
	page, _, err := requestWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.EpisodePage, error) {
		return pager.GetEpisodePage(ctx, candidate, itemID, start)
	})
	if err != nil || !a.isSourceVisible(*src) {
		return model.EpisodePage{}, err
	}
	if hist, _ := a.store.GetWatchHistory(sourceID, itemID); hist != nil {
		for i := range page.Episodes {
			if page.Episodes[i].ID == hist.EpisodeID {
				page.Episodes[i].PositionSec = hist.PositionSec
				page.Episodes[i].DurationSec = hist.DurationSec
				page.Episodes[i].Played = hist.Completed
			}
		}
	}
	return page, nil
}

// lookupPagedEpisode resolves a selected or saved episode outside the cached first page.
func (a *App) lookupPagedEpisode(src model.MediaSource, itemID, episodeID, title string) (model.EpisodeItem, error) {
	if strings.TrimSpace(episodeID) == "" {
		return model.EpisodeItem{}, nil
	}
	pager := a.episodePager(src.Type)
	if pager == nil {
		return model.EpisodeItem{}, nil
	}
	episode, _, err := requestWithSourceLine(a, src, 10*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.EpisodeItem, error) {
		return pager.GetEpisodeByID(ctx, candidate, itemID, episodeID, title)
	})
	return episode, err
}
