package source

import (
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestRegistry_CapabilitiesLookup(t *testing.T) {
	reg := NewDefaultRegistry(nil, nil, nil, nil)

	for _, st := range []string{model.SourceEmby, model.SourceJellyfin, model.SourcePlex, model.SourceAniRSS, model.SourceLocal} {
		if _, err := reg.Get(st); err != nil {
			t.Fatalf("expected provider registered for %s, got err=%v", st, err)
		}
	}

	if _, ok := reg.AsFavorite(model.SourceEmby); !ok {
		t.Fatalf("expected emby to support FavoriteProvider")
	}
	if _, ok := reg.AsFavorite(model.SourcePlex); ok {
		t.Fatalf("expected plex not to implement server FavoriteProvider")
	}
	if _, ok := reg.AsHistory(model.SourcePlex); !ok {
		t.Fatalf("expected plex to support HistoryProvider")
	}
	if _, ok := reg.AsReporter(model.SourceEmby); !ok {
		t.Fatalf("expected emby to support PlaybackReporter")
	}
	if _, ok := reg.AsSearch(model.SourceAniRSS); !ok {
		t.Fatalf("expected anirss to support SearchProvider")
	}
	if _, ok := reg.AsShelf(model.SourceLocal); ok {
		t.Fatalf("expected local not to implement remote ShelfProvider")
	}
}
