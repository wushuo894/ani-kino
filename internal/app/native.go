package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/model"
	"golang.org/x/sync/singleflight"
)

// NativeChange 仅传递失效通知，真正的数据由应用按当前身份和可见范围重新读取。
type NativeChange struct {
	SourceID  string `json:"sourceId"`
	LibraryID string `json:"libraryId"`
	Kind      string `json:"kind"`
}

var nativeChangedEvent = mygo.NewEvent[NativeChange]("native-changed")

type nativeListener struct {
	url, user, token string
	cancel           context.CancelFunc
}

type nativeListeners struct {
	probes  singleflight.Group
	mu      sync.Mutex
	sources map[string]*nativeListener
}

// SyncNativeSources 只监听当前可见的原生源。切换账号、线路、隐私模式或退出时关闭旧连接。
func (a *App) SyncNativeSources(ids []string) {
	state := &a.nativeListeners
	state.mu.Lock()
	defer state.mu.Unlock()
	wanted := map[string]bool{}
	if state.sources == nil {
		state.sources = make(map[string]*nativeListener)
	}
	for _, id := range ids {
		src, err := a.store.GetSource(id)
		if err != nil || src == nil || src.Type != model.SourceEmby || !a.isSourceVisible(*src) {
			continue
		}
		wanted[id] = true
		if old := state.sources[id]; old != nil {
			if old.url == src.URL && old.user == src.UserID && old.token == src.Token {
				continue
			}
			old.cancel()
		}
		ctx, cancel := context.WithCancel(context.Background())
		listener := &nativeListener{src.URL, src.UserID, src.Token, cancel}
		state.sources[id] = listener
		go a.watchNativeSource(ctx, *src, listener)
	}
	for id, old := range state.sources {
		if !wanted[id] {
			old.cancel()
			delete(state.sources, id)
		}
	}
}

// watchNativeSource 合并断线期间丢失的变更。首次连接已有首页加载，无需再全量查询。
func (a *App) watchNativeSource(ctx context.Context, src model.MediaSource, listener *nativeListener) {
	connected := false
	a.emby.ListenNative(ctx, src, func(kind, library string) {
		if ctx.Err() != nil {
			return
		}
		if kind == "Connected" {
			if !connected {
				connected = true
				return
			}
			kind = "Reconnected"
		}
		if kind == "LibraryChanged" || kind == "Reconnected" {
			a.invalidatePlayDetailCache(src.ID, "")
		}
		a.winMu.RLock()
		win := a.mainWin
		a.winMu.RUnlock()
		if win != nil && !win.IsDestroyed() {
			_ = nativeChangedEvent.Emit(win, NativeChange{src.ID, library, kind})
		}
	})
	state := &a.nativeListeners
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.sources[src.ID] == listener {
		delete(state.sources, src.ID)
	}
}

// RefreshNativeLibrary 只加载收到变更通知的栏目。读取期间丧失访问权限时不返回旧内容。
func (a *App) RefreshNativeLibrary(sourceID, libraryID string) ([]model.MediaShelf, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) || src.Type != model.SourceEmby || libraryID == "" {
		return nil, errors.New("无法读取媒体库")
	}
	rows, _, err := requestWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaShelf, error) {
		return a.emby.NativeShelves(ctx, candidate, libraryID, 24)
	})
	if err != nil {
		return nil, err
	}
	current, err := a.store.GetSource(sourceID)
	if err != nil || current == nil || current.UserID != src.UserID || !a.isSourceVisible(*current) {
		return nil, errors.New("播放源已变化")
	}
	return rows, nil
}

// LoadNativeSeason 补充选中季的卡片，保留原始跨季队列及续播位置。
func (a *App) LoadNativeSeason(sourceID, itemID string, season int) ([]model.EpisodeItem, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) || src.Type != model.SourceEmby || itemID == "" || season < 0 {
		return nil, errors.New("无法读取分集")
	}
	eps, _, err := requestWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.EpisodeItem, error) {
		return a.emby.NativeSeason(ctx, candidate, itemID, season)
	})
	if err != nil {
		return nil, err
	}
	current, err := a.store.GetSource(sourceID)
	if err != nil || current == nil || current.UserID != src.UserID || !a.isSourceVisible(*current) {
		return nil, errors.New("播放源已变化")
	}
	return eps, nil
}

// NativeServer 是用户主动发现的局域网候选，选中后仍须使用常规登录验证服务器。
type NativeServer struct {
	Name           string `json:"name"`
	Address        string `json:"address"`
	ProductVersion string `json:"productVersion"`
}

// DiscoverAniKinoServers 只发送无凭据的 Emby 局域网发现消息，收到的地址仅供用户预填。
func (a *App) DiscoverAniKinoServers() ([]NativeServer, error) {
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(1600 * time.Millisecond))
	if _, err := conn.WriteToUDP([]byte("who is EmbyServer?"), &net.UDPAddr{IP: net.IPv4bcast, Port: 7359}); err != nil {
		return nil, err
	}
	var buf [2048]byte
	seen := map[string]bool{}
	out := []NativeServer{}
	for len(out) < 24 {
		n, _, err := conn.ReadFromUDP(buf[:])
		if err != nil {
			break
		}
		var info struct {
			NativeServer
			ID, ProductName string
		}
		if json.Unmarshal(buf[:n], &info) != nil || info.ProductName != "AniKinoServer" || info.ID == "" || seen[info.ID] {
			continue
		}
		u, err := url.Parse(info.Address)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			continue
		}
		info.Address = strings.TrimRight(u.String(), "/")
		seen[info.ID] = true
		out = append(out, info.NativeServer)
	}
	return out, nil
}

// LoadNativeEpisode 选集停留与立即起播共享一次请求，只替换同一份详情缓存中的目标文件。
func (a *App) LoadNativeEpisode(sourceID, itemID, episodeID string) (model.EpisodeItem, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) || src.Type != model.SourceEmby || itemID == "" || episodeID == "" {
		return model.EpisodeItem{}, errors.New("无法读取分集")
	}
	entry, ok := a.cachedEpisodeIndex(sourceID, itemID)
	if !ok {
		return model.EpisodeItem{}, errors.New("分集缓存已过期")
	}
	i := findEpisodeIndexInSlice(entry.detail.Episodes, episodeID)
	if i < 0 {
		return model.EpisodeItem{}, errors.New("分集已变化")
	}
	if !entry.detail.Episodes[i].MediaPending {
		return entry.detail.Episodes[i], nil
	}
	key := playDetailCacheKey(sourceID, itemID)
	// 以本次索引的有效期区分先后两批详情，换线或重新登录不会加入旧请求。
	value, err, _ := a.nativeListeners.probes.Do(key+"\x00"+episodeID+"\x00"+entry.episodesUntil.String(), func() (any, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		ep, err := a.emby.NativeEpisode(ctx, *src, itemID, episodeID)
		if err != nil {
			return nil, err
		}
		a.detailCacheMu.Lock()
		defer a.detailCacheMu.Unlock()
		current, exists := a.detailCache[key]
		if !exists || current.episodesUntil != entry.episodesUntil {
			return nil, errors.New("播放源已刷新")
		}
		// 其他读者可能持有旧选集切片，复制后再回填，避免并发写入。
		current.detail.Episodes = append([]model.EpisodeItem(nil), current.detail.Episodes...)
		current.detail.Episodes[i] = ep
		a.detailCache[key] = current
		return ep, nil
	})
	if err != nil {
		return model.EpisodeItem{}, err
	}
	return value.(model.EpisodeItem), nil
}
