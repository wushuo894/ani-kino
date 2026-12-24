package source

import (
	"context"

	"github.com/wushuo894/ani-kino/internal/model"
)

// Provider 统一播放源适配器接口，屏蔽 Emby / Jellyfin / Plex / Local 差异。
type Provider interface {
	Type() string
	TestConnection(ctx context.Context, src model.MediaSource) error
	ListItems(ctx context.Context, src model.MediaSource) ([]model.MediaItem, error)
	GetPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error)
}
