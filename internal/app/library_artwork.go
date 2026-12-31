package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

// hydrateItemURLs 将原始图片路径映射到本地流服务。
func (a *App) hydrateItemURLs(item *model.MediaItem) {
	item.PosterURL = a.stream.FileURL(item.PosterPath)
	item.BackdropURL = a.stream.FileURL(item.BackdropPath)
	item.LogoURL = a.stream.FileURL(item.LogoPath)
}

// collectLocalBackdropURLs 扫描本地作品目录及 extrafanart 子目录中的多张背景图，供详情页定时淡入淡出轮播。
func (a *App) collectLocalBackdropURLs(item *model.MediaItem) []string {
	if item == nil {
		return nil
	}
	seen := make(map[string]struct{}, 8)
	out := make([]string, 0, 8)
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		key := filepath.Clean(p)
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if _, ok := seen[key]; ok {
			return
		}
		u := a.stream.FileURL(p)
		if u == "" {
			return
		}
		seen[key] = struct{}{}
		out = append(out, u)
	}

	if item.BackdropPath != "" {
		addPath(item.BackdropPath)
	}
	for _, bp := range item.BackdropPaths {
		addPath(bp)
	}
	dir := strings.TrimSpace(item.DirPath)
	if dir == "" {
		return out
	}
	isImgExt := func(name string) bool {
		switch strings.ToLower(filepath.Ext(name)) {
		case ".jpg", ".jpeg", ".png", ".webp", ".gif":
			return true
		default:
			return false
		}
	}
	isBackdropName := func(name string) bool {
		stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		return strings.HasPrefix(stem, "fanart") ||
			strings.HasPrefix(stem, "backdrop") ||
			strings.HasPrefix(stem, "background")
	}

	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				if strings.EqualFold(e.Name(), "extrafanart") {
					subDir := filepath.Join(dir, e.Name())
					if subEntries, sErr := os.ReadDir(subDir); sErr == nil {
						for _, se := range subEntries {
							if !se.IsDir() && isImgExt(se.Name()) {
								addPath(filepath.Join(subDir, se.Name()))
								if len(out) >= 12 {
									return out
								}
							}
						}
					}
				}
				continue
			}
			if isImgExt(e.Name()) && isBackdropName(e.Name()) {
				addPath(filepath.Join(dir, e.Name()))
				if len(out) >= 12 {
					return out
				}
			}
		}
	}
	return out
}

// hydrateHistoryItemMedia 统一修复观看历史与继续观看条目的封面/剧照 URL：
// 1) 本地或已在本机扫描的远程文件系统源优先用本机 PosterPath/BackdropPath；
// 2) 本机索引没有图片时，用历史快照中的同步引用或旧地址恢复。
func (a *App) hydrateHistoryItemMedia(item *model.MediaItem) {
	if item == nil {
		return
	}
	if isLocalIndexedSource(item.SourceType) {
		if item.PosterPath != "" {
			item.PosterURL = a.stream.FileURL(item.PosterPath)
		} else {
			item.PosterURL = a.remapStreamURL(item.PosterURL)
		}
		if item.BackdropPath != "" {
			item.BackdropURL = a.stream.FileURL(item.BackdropPath)
		} else {
			item.BackdropURL = a.remapStreamURL(item.BackdropURL)
		}
		if item.LogoPath != "" {
			item.LogoURL = a.stream.FileURL(item.LogoPath)
		} else {
			item.LogoURL = a.remapStreamURL(item.LogoURL)
		}
		return
	}
	item.PosterURL = a.remapStreamURL(item.PosterURL)
	item.BackdropURL = a.remapStreamURL(item.BackdropURL)
	item.LogoURL = a.remapStreamURL(item.LogoURL)
}

// remapStreamURL 从同步图片引用生成访问地址，旧版保存在本机的快照也可在重启后继续使用。
func (a *App) remapStreamURL(raw string) string {
	if raw == "" || a.stream == nil {
		return raw
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "http://127.0.0.1:") {
		ref := model.PortableHistoryImageURL(raw)
		if name, ok := strings.CutPrefix(ref, model.HistoryTMDBImagePrefix); ok && a.paths != nil && a.paths.CacheDir != "" {
			return a.stream.FileURL(filepath.Join(a.paths.CacheDir, "tmdb", name))
		}
		if strings.HasPrefix(ref, model.HistoryRemoteImagePath+"?") {
			return a.stream.BaseURL() + ref
		}
		// 旧的本机快照仍可能指向当前设备的文件，只替换监听地址。
		if rest, ok := strings.CutPrefix(raw, "http://127.0.0.1:"); ok {
			if i := strings.IndexByte(rest, '/'); i > 0 {
				return a.stream.BaseURL() + rest[i:]
			}
		}
		return ""
	}
	return raw
}
