package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/scraper"
	"github.com/wushuo894/ani-kino/internal/source/local"
	"github.com/wushuo894/ani-kino/internal/store"
	"log"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ScanMediaItem 触发单个作品（剧集/电影）的扫描与元数据刷新（兼容 Emby / Jellyfin / Plex / 本地源 / ANI-RSS）。
func (a *App) ScanMediaItem(sourceID, itemID string) (string, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil {
		return "", fmt.Errorf("未找到播放源：%w", err)
	}
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.emby.RefreshLibrary(ctx, *src, itemID); err != nil {
			return "", fmt.Errorf("触发服务端扫描失败：%w", err)
		}
		return "已通知服务端开始扫描该作品", nil
	case model.SourcePlex:
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.plex.RefreshItem(ctx, *src, itemID); err != nil {
			return "", fmt.Errorf("触发 Plex 扫描失败：%w", err)
		}
		return "已通知 Plex 服务端开始扫描该作品", nil
	case model.SourceAniRSS:
		if err := a.RefreshAniRSSItem(sourceID, itemID); err != nil {
			return "", err
		}
		return "已触发 ANI-RSS 刷新该订阅", nil
	case model.SourceLocal, model.SourceWebDAV, model.SourceOpenList, model.SourceSMB, model.SourceNFS:
		cfg, err := a.store.GetSettings()
		if err != nil {
			return "", err
		}
		if !src.ScrapeEnabled || !a.hasAnyScraperAvailableForSource(cfg, src) {
			if err := a.ScanLocalSource(sourceID); err != nil {
				return "", err
			}
			return "已开始重新扫描媒体库", nil
		}
		item, err := a.store.GetLocalItem(itemID)
		if err != nil || item == nil {
			return "", fmt.Errorf("未找到本地作品：%w", err)
		}
		eps, err := a.store.ListLocalEpisodes(itemID)
		if err != nil {
			return "", err
		}
		sharedDir := false
		if all, listErr := a.store.ListLocalItems(item.SourceID); listErr == nil {
			for _, other := range all {
				if other.ID != item.ID && other.DirPath == item.DirPath {
					sharedDir = true
					break
				}
			}
		}
		fileStem, skipLocalWrite := resolveLocalWritePrefix(sharedDir, *item, eps)
		ctx, cancel := context.WithTimeout(context.Background(), singleScrapeTimeout(src.ScrapeDelayMs, len(eps)))
		defer cancel()
		out := a.newScraperEngineForSource(cfg, src).ScrapeOne(ctx, scraper.ScrapeTask{
			Item:           *item,
			Episodes:       eps,
			CleanTitle:     item.Title,
			HintYear:       item.Year,
			HintTMDBID:     item.TMDBID,
			EpisodeGroupID: item.EpisodeGroupID,
			SkipNFO:        skipLocalWrite,
			SkipArtwork:    skipLocalWrite,
			FileStemPrefix: fileStem,
			LockResult:     item.MetadataLocked,
		})
		if out.Err != nil {
			return "", fmt.Errorf("扫描刮削失败：%w", out.Err)
		}
		if !out.Matched {
			return "", errors.New("未在 TMDB 匹配到该作品，请在详情页手动识别")
		}
		if err := a.store.UpsertLocalItemWithEpisodes(item.SourceID, out.Item, out.Episodes); err != nil {
			return "", err
		}
		return fmt.Sprintf("已完成「%s」的扫描与刮削", out.Item.Title), nil
	default:
		return "", errors.New("当前播放源不支持作品扫描")
	}
}

// ScanMediaLibrary 触发指定媒体库扫描：本地源执行本地目录扫描与刮削，Emby / Jellyfin / Plex 通知服务端刷新对应媒体库。
func (a *App) ScanMediaLibrary(sourceID, libraryID string) (string, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return "", fmt.Errorf("未找到播放源：%w", err)
	}
	switch src.Type {
	case model.SourceLocal, model.SourceWebDAV, model.SourceOpenList, model.SourceSMB, model.SourceNFS:
		if err := a.ScanLocalSource(sourceID); err != nil {
			return "", err
		}
		return "已开始扫描媒体库", nil
	case model.SourceEmby, model.SourceJellyfin:
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.emby.RefreshLibrary(ctx, *src, libraryID); err != nil {
			return "", fmt.Errorf("触发服务端扫描失败：%w", err)
		}
		return "已通知服务端开始扫描该媒体库", nil
	case model.SourcePlex:
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.plex.RefreshLibrary(ctx, *src, libraryID); err != nil {
			return "", fmt.Errorf("触发 Plex 扫描失败：%w", err)
		}
		return "已通知 Plex 服务端开始扫描该媒体库", nil
	default:
		return "", errors.New("当前播放源不支持媒体库扫描")
	}
}

// UpdateLibraryCoverImage 更换 Emby / Jellyfin 指定媒体库的封面图片（需服务端管理员权限）。
// dataURL 支持标准 data:image/(png|jpeg|webp);base64,... 字符串。
func (a *App) UpdateLibraryCoverImage(sourceID, libraryID, dataURL string) error {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil {
		return fmt.Errorf("未找到播放源：%w", err)
	}
	if src.Type != model.SourceEmby && src.Type != model.SourceJellyfin {
		return errors.New("当前仅支持为 Emby / Jellyfin 媒体库更换服务端封面图片")
	}

	raw := strings.TrimSpace(dataURL)
	if raw == "" {
		return errors.New("请先选择或生成封面图片")
	}
	contentType := "image/jpeg"
	b64Part := raw
	if strings.HasPrefix(raw, "data:") {
		commaIdx := strings.IndexByte(raw, ',')
		if commaIdx < 0 {
			return errors.New("图片数据格式无效")
		}
		header := raw[5:commaIdx]
		b64Part = raw[commaIdx+1:]
		if semiIdx := strings.IndexByte(header, ';'); semiIdx > 0 {
			contentType = strings.TrimSpace(header[:semiIdx])
		} else if header != "" {
			contentType = strings.TrimSpace(header)
		}
	}
	imgBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64Part))
	if err != nil || len(imgBytes) == 0 {
		return errors.New("图片 Base64 解码失败")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return a.emby.UploadLibraryPrimaryImage(ctx, *src, libraryID, imgBytes, contentType)
}

// CountShelfItems 极速查询指定媒体库的真实作品总数（用于 Emby / Jellyfin 封面生成等场景，避免仅统计首页货架前 24 条）。
func (a *App) CountShelfItems(sourceID, libraryID string) (int, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil {
		return 0, fmt.Errorf("未找到播放源：%w", err)
	}
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return a.emby.CountLibraryItems(ctx, *src, libraryID)
	default:
		return 0, nil
	}
}

// GetLibraryScanProgress 查询指定媒体库的实时扫描进度（支持本地媒体库、Emby、Jellyfin 与 Plex）。
func (a *App) GetLibraryScanProgress(sourceID, libraryID string) model.LibraryScanProgress {
	out := model.LibraryScanProgress{
		SourceID:  sourceID,
		LibraryID: libraryID,
		Progress:  -1,
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil {
		return out
	}
	switch src.Type {
	case model.SourceLocal, model.SourceWebDAV, model.SourceOpenList, model.SourceSMB, model.SourceNFS:
		p := a.GetScanProgress(sourceID)
		out.Running = p.Running
		out.Message = p.Message
		out.LastError = p.LastError
		if p.Running {
			// 解析「正在刮削 (3/10)：...」中的精确进度
			if lIdx := strings.Index(p.Message, "("); lIdx >= 0 {
				if rIdx := strings.Index(p.Message[lIdx+1:], ")"); rIdx > 0 {
					parts := strings.SplitN(p.Message[lIdx+1:lIdx+1+rIdx], "/", 2)
					if len(parts) == 2 {
						if done, err1 := strconv.Atoi(strings.TrimSpace(parts[0])); err1 == nil {
							if total, err2 := strconv.Atoi(strings.TrimSpace(parts[1])); err2 == nil && total > 0 {
								out.Progress = math.Min(100, math.Max(0, float64(done)*100.0/float64(total)))
							}
						}
					}
				}
			}
		}
		return out
	case model.SourceEmby, model.SourceJellyfin:
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if p, err := a.emby.GetLibraryScanProgress(ctx, *src, libraryID); err == nil {
			return p
		}
	case model.SourcePlex:
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if p, err := a.plex.GetLibraryScanProgress(ctx, *src, libraryID); err == nil {
			return p
		}
	}
	return out
}

// SetLocalMetadataLocked 切换单个本地作品的元数据锁定状态（锁定后自动扫描与默认批量强制刮削均跳过该条目）。
func (a *App) SetLocalMetadataLocked(sourceID, itemID string, locked bool) error {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !isLocalIndexedSource(src.Type) {
		return errors.New("仅本地目录或 WebDAV 播放源支持锁定元数据")
	}
	return a.store.SetLocalItemMetadataLocked(itemID, locked)
}

// ForceRescrapeLocalSource 按细粒度选项强制重新刮削指定本地媒体库（支持单独勾选元数据、本地 NFO、本地图片）。
func (a *App) ForceRescrapeLocalSource(sourceID string, opts model.ForceScrapeOptions) error {
	if !opts.OverwriteMetadata && !opts.OverwriteNFO && !opts.OverwriteImages {
		return errors.New("请至少勾选一项要强制刮削的内容")
	}
	if opts.OverwriteMetadata || opts.OverwriteImages {
		cfg, _ := a.store.GetSettings()
		src, _ := a.store.GetSource(sourceID)
		if !a.hasAnyScraperAvailableForSource(cfg, src) {
			return errors.New("当前媒体库没有可用的刮削源，请检查 TMDB API Key 或媒体库独立刮削源配置")
		}
	}
	return a.scanLocalSource(sourceID, &opts)
}

// ForceRescrapeLocalItem 按细粒度选项强制重新刮削单个本地作品（支持单独勾选元数据、本地 NFO、本地图片）。
func (a *App) ForceRescrapeLocalItem(sourceID, itemID string, opts model.ForceScrapeOptions) (string, error) {
	if !opts.OverwriteMetadata && !opts.OverwriteNFO && !opts.OverwriteImages {
		return "", errors.New("请至少勾选一项要强制刮削的内容")
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !isLocalIndexedSource(src.Type) {
		return "", errors.New("仅本地目录或 WebDAV 播放源支持强制重新刮削")
	}
	item, err := a.store.GetLocalItem(itemID)
	if err != nil || item == nil {
		return "", fmt.Errorf("未找到本地作品：%w", err)
	}
	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return "", err
	}
	sharedDir := false
	if all, listErr := a.store.ListLocalItems(item.SourceID); listErr == nil {
		for _, other := range all {
			if other.ID != item.ID && other.DirPath == item.DirPath {
				sharedDir = true
				break
			}
		}
	}

	fileStem, skipLocalWrite := resolveLocalWritePrefix(sharedDir, *item, eps)

	// 仅勾选「覆盖本地 .nfo」：直接使用库内已有元数据重写 NFO，无需请求 TMDB
	if opts.OverwriteNFO && !opts.OverwriteMetadata && !opts.OverwriteImages {
		if skipLocalWrite || item.DirPath == "" {
			return "", errors.New("多部作品共用同一目录且无法区分文件名前缀，已跳过写入 NFO")
		}
		if err := scraper.WriteLocalNFOWithStem(*item, fileStem); err != nil {
			return "", fmt.Errorf("写入本地 NFO 失败：%w", err)
		}
		if item.MediaType == "series" {
			if err := scraper.WriteSeasonNFOs(*item, eps, nil); err != nil {
				return "", fmt.Errorf("写入本地季 NFO 失败：%w", err)
			}
			if err := scraper.WriteEpisodeNFOs(*item, eps); err != nil {
				return "", fmt.Errorf("写入本地单集 NFO 失败：%w", err)
			}
		}
		return fmt.Sprintf("已覆盖写入「%s」的本地 NFO 文件", item.Title), nil
	}

	cfg, err := a.store.GetSettings()
	if err != nil {
		return "", err
	}
	if !a.hasAnyScraperAvailableForSource(cfg, src) {
		return "", errors.New("当前媒体库没有可用的刮削源，请检查 TMDB API Key 或媒体库独立刮削源配置")
	}
	srcScrape := resolveSourceScrapeOptions(cfg, src)
	ctx, cancel := context.WithTimeout(context.Background(), singleScrapeTimeout(src.ScrapeDelayMs, len(eps)))
	defer cancel()
	out := a.newScraperEngineForSource(cfg, src).ScrapeOne(ctx, scraper.ScrapeTask{
		Item:                 *item,
		Episodes:             eps,
		CleanTitle:           item.Title,
		HintYear:             item.Year,
		HintTMDBID:           item.TMDBID,
		EpisodeGroupID:       item.EpisodeGroupID,
		SkipNFO:              skipLocalWrite || (!opts.OverwriteNFO && !srcScrape.writeNFO),
		SkipArtwork:          skipLocalWrite,
		FileStemPrefix:       fileStem,
		ForceOverwriteNFO:    opts.OverwriteNFO,
		ForceOverwriteImages: opts.OverwriteImages,
		ImagesOnly:           !opts.OverwriteMetadata && opts.OverwriteImages,
		LockResult:           item.MetadataLocked,
	})
	if out.Err != nil {
		return "", fmt.Errorf("强制刮削失败：%w", out.Err)
	}
	if !out.Matched {
		return "", errors.New("未在 TMDB 匹配到该作品，请在详情页手动识别")
	}
	if err := a.store.UpsertLocalItemWithEpisodes(item.SourceID, out.Item, out.Episodes); err != nil {
		return "", err
	}
	return fmt.Sprintf("已完成「%s」的强制刮削", out.Item.Title), nil
}

// DeleteLocalItemMetadata 快速删除单个本地作品磁盘上的刮削元数据（.nfo 与/或本地刮削图片），绝不删除视频或字幕文件。
func (a *App) DeleteLocalItemMetadata(sourceID, itemID string, deleteNFO, deleteImages bool) (string, error) {
	if !deleteNFO && !deleteImages {
		return "", errors.New("请至少勾选一项要删除的元数据")
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || src.Type != model.SourceLocal {
		return "", errors.New("仅本地播放源支持删除本地元数据")
	}
	item, err := a.store.GetLocalItem(itemID)
	if err != nil || item == nil {
		return "", fmt.Errorf("未找到本地作品：%w", err)
	}
	if item.SourceID != sourceID {
		return "", errors.New("作品不属于当前播放源")
	}
	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return "", err
	}
	sharedDir := false
	all, listErr := a.store.ListLocalItems(item.SourceID)
	if listErr != nil {
		return "", listErr
	}
	for _, other := range all {
		if other.ID != item.ID && other.DirPath == item.DirPath {
			sharedDir = true
			break
		}
	}
	fileStem, skipLocal := resolveLocalWritePrefix(sharedDir, *item, eps)
	if skipLocal {
		return "", errors.New("多部作品共用同一目录且无法区分文件名前缀，已中止删除以防误删")
	}

	res, err := scraper.DeleteLocalItemMetadata(*item, eps, fileStem, deleteNFO, deleteImages)
	if err != nil {
		return "", fmt.Errorf("删除本地元数据失败：%w", err)
	}

	// 同步清理库内已失效的本地图片路径、NFO 状态与增量指纹，避免 404 死链及下次扫描被跳过
	if reconcileDeletedItemMetadata(item, eps, deleteNFO, deleteImages) {
		if err := a.store.UpdateCleanedMetadata(*item, eps, deleteImages); err != nil {
			return "", fmt.Errorf("清理后同步作品索引失败：%w", err)
		}
	}
	return formatDeleteMetadataSummary(res), nil
}

// DeleteLocalSourceMetadata 快速删除整个本地播放源所有根目录下的刮削元数据（.nfo 与/或本地刮削图片），绝不删除视频或字幕文件。
func (a *App) DeleteLocalSourceMetadata(sourceID string, deleteNFO, deleteImages bool) (string, error) {
	if !deleteNFO && !deleteImages {
		return "", errors.New("请至少勾选一项要删除的元数据")
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || src.Type != model.SourceLocal {
		return "", errors.New("仅本地播放源支持删除本地元数据")
	}
	if len(src.LocalPaths) == 0 {
		return "", errors.New("该本地播放源未配置目录")
	}
	res, err := scraper.DeleteLocalDirMetadata(src.LocalPaths, deleteNFO, deleteImages)
	if err != nil {
		return "", fmt.Errorf("删除本地元数据失败：%w", err)
	}

	// 同步清理该本地源在 SQLite 中所有已失效的本地图片路径、NFO 状态与增量指纹
	items, err := a.store.ListLocalItems(sourceID)
	if err != nil {
		return "", fmt.Errorf("清理后读取作品列表失败：%w", err)
	}
	for _, it := range items {
		var eps []model.EpisodeItem
		// 仅清理 NFO 时无需加载或替换分集，清理图片才需要完整背景图和缩略图路径。
		if deleteImages {
			full, err := a.store.GetLocalItem(it.ID)
			if err != nil {
				return "", fmt.Errorf("读取作品 %s 失败：%w", it.Title, err)
			}
			it = *full
			eps, err = a.store.ListLocalEpisodes(it.ID)
			if err != nil {
				return "", fmt.Errorf("读取 %s 分集失败：%w", it.Title, err)
			}
		}
		if reconcileDeletedItemMetadata(&it, eps, deleteNFO, deleteImages) {
			if err := a.store.UpdateCleanedMetadata(it, eps, deleteImages); err != nil {
				return "", fmt.Errorf("清理后同步 %s 索引失败：%w", it.Title, err)
			}
		}
	}
	return formatDeleteMetadataSummary(res), nil
}

// reconcileDeletedItemMetadata 清理单个条目在磁盘删除元数据后失效的图片路径、NFO 状态与增量指纹。
func reconcileDeletedItemMetadata(item *model.MediaItem, eps []model.EpisodeItem, deleteNFO, deleteImages bool) bool {
	if item == nil {
		return false
	}
	changed := false
	if (deleteNFO || deleteImages) && item.Fingerprint != "" {
		item.Fingerprint = ""
		changed = true
	}
	if deleteNFO && item.ScrapeStatus == "nfo" {
		item.ScrapeStatus = ""
		changed = true
	}
	if deleteImages {
		if item.PosterPath != "" && !localFileExists(item.PosterPath) {
			item.PosterPath = ""
			changed = true
		}
		if item.BackdropPath != "" && !localFileExists(item.BackdropPath) {
			item.BackdropPath = ""
			changed = true
		}
		if item.LogoPath != "" && !localFileExists(item.LogoPath) {
			item.LogoPath = ""
			changed = true
		}
		if len(item.BackdropPaths) > 0 {
			kept := make([]string, 0, len(item.BackdropPaths))
			for _, p := range item.BackdropPaths {
				if localFileExists(p) {
					kept = append(kept, p)
				}
			}
			if len(kept) != len(item.BackdropPaths) {
				item.BackdropPaths = kept
				changed = true
			}
		}
		for i := range eps {
			if eps[i].ThumbPath != "" && !localFileExists(eps[i].ThumbPath) {
				eps[i].ThumbPath = ""
				changed = true
			}
		}
	}
	return changed
}

func formatDeleteMetadataSummary(res scraper.DeleteLocalMetadataResult) string {
	if res.DeletedNFO == 0 && res.DeletedImages == 0 {
		return "未找到可删除的本地元数据文件"
	}
	parts := make([]string, 0, 2)
	if res.DeletedNFO > 0 {
		parts = append(parts, fmt.Sprintf("%d 个 .nfo", res.DeletedNFO))
	}
	if res.DeletedImages > 0 {
		parts = append(parts, fmt.Sprintf("%d 张本地图片", res.DeletedImages))
	}
	return "已删除 " + strings.Join(parts, "、")
}

func localFileExists(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// resolveLocalWritePrefix 为平铺在同一目录下的多部电影生成独立视频文件名前缀（<视频名>.nfo / <视频名>-poster / <视频名>-fanart），
// 避免互相覆盖；若无法提取唯一前缀则跳过写入目录级文件。
func resolveLocalWritePrefix(sharedDir bool, item model.MediaItem, eps []model.EpisodeItem) (fileStem string, skip bool) {
	if mediafs.IsRemotePath(item.DirPath) {
		return "", true
	}
	if !sharedDir {
		return "", false
	}
	if item.MediaType == "series" || len(eps) == 0 {
		return "", true
	}
	fp := strings.TrimSpace(eps[0].FilePath)
	if fp == "" {
		return "", true
	}
	stem := strings.TrimSuffix(filepath.Base(fp), filepath.Ext(fp))
	if stem == "" {
		return "", true
	}
	return stem, false
}

// ScanLocalSource 异步扫描指定本地播放源目录并写入 SQLite。
func (a *App) ScanLocalSource(sourceID string) error {
	return a.scanLocalSource(sourceID, nil)
}

func (a *App) scanLocalSource(sourceID string, forceOpts *model.ForceScrapeOptions) error {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return fmt.Errorf("未找到播放源：%w", err)
	}
	if !isLocalIndexedSource(src.Type) {
		return errors.New("仅本地目录或 WebDAV 播放源支持目录扫描")
	}

	a.scanMu.Lock()
	if cur, ok := a.scanProgress[sourceID]; ok && cur.Running {
		a.scanMu.Unlock()
		return errors.New("该播放源正在扫描中")
	}
	initMsg := "正在准备扫描目录..."
	if forceOpts != nil {
		initMsg = "正在准备强制重新刮削..."
	}
	scanCtx, scanCancel := context.WithCancel(context.Background())
	if a.scanCancels == nil {
		a.scanCancels = make(map[string]context.CancelFunc)
	}
	a.scanCancels[sourceID] = scanCancel
	a.scanMu.Unlock()

	makeProg := func(stage string, running bool, scanned, items, episodes, done, total int, curTitle, msg, lastErr string) model.ScanProgress {
		pct := -1.0
		if total > 0 {
			pct = math.Min(100, math.Max(0, float64(done)*100.0/float64(total)))
		} else if stage == "done" {
			pct = 100
		}
		return model.ScanProgress{
			SourceID:     sourceID,
			SourceName:   src.Name,
			SourceType:   src.Type,
			Running:      running,
			Stage:        stage,
			Scanned:      scanned,
			Items:        items,
			Episodes:     episodes,
			Done:         done,
			Total:        total,
			Percent:      pct,
			CurrentTitle: curTitle,
			Message:      msg,
			LastError:    lastErr,
			UpdatedAt:    time.Now().UnixMilli(),
		}
	}
	started := time.Now()
	a.publishScanProgress(makeProg("scanning", true, 0, 0, 0, 0, 0, "", initMsg, ""), true)
	log.Printf("[AniKino][Scanner] scan_started source=%q type=%q roots=%d force=%t", sourceID, src.Type, len(src.LocalPaths), forceOpts != nil)

	go func() {
		defer func() {
			scanCancel()
			a.scanMu.Lock()
			delete(a.scanCancels, sourceID)
			a.scanMu.Unlock()
		}()

		var scrapedMatched, scrapeFailures, indexedItems, indexedEpisodes int
		preservedIndex := false
		// 扫描进度继续发往界面，每个终态附带一条文件日志。
		finish := func(prog model.ScanProgress, stage, errorKind string) {
			log.Printf("[AniKino][Scanner] scan_finished source=%q type=%q result=%s stage=%s elapsedMs=%d scanned=%d items=%d episodes=%d indexedItems=%d indexedEpisodes=%d scraped=%d scrapeFailures=%d preservedIndex=%t error=%s",
				sourceID, src.Type, prog.Stage, stage, time.Since(started).Milliseconds(), prog.Scanned, prog.Items, prog.Episodes,
				indexedItems, indexedEpisodes, scrapedMatched, scrapeFailures, preservedIndex, errorKind)
			a.publishScanProgress(prog, true)
		}
		cfg, _ := a.store.GetSettings()
		enableScrape := (src.ScrapeEnabled || forceOpts != nil) && a.hasAnyScraperAvailableForSource(cfg, src)
		onlyRewriteNFO := forceOpts != nil && forceOpts.OverwriteNFO && !forceOpts.OverwriteMetadata && !forceOpts.OverwriteImages

		// 先批量读取已有索引，用于增量跳过、保留手动锁定元数据与冷却期过滤（仅 2 次 SQL，消除 N+1）
		existingByID := map[string]model.MediaItem{}
		existingEpsByID := map[string][]model.EpisodeItem{}
		// 旧索引读取失败时终止扫描，避免误覆盖手动识别结果。
		prevItems, readErr := a.store.ListLocalItems(sourceID)
		if readErr == nil {
			for _, it := range prevItems {
				existingByID[it.ID] = it
			}
			existingEpsByID, readErr = a.store.ListLocalEpisodesBySource(sourceID)
		}
		if readErr != nil {
			preservedIndex = true
			finish(makeProg("error", false, 0, 0, 0, 0, 0, "", "无法读取旧索引", readErr.Error()), "read_index", netproxy.DiagnosticError(readErr))
			return
		}

		// 以已提交的快照为准生成写入差量。只有作品字段变化时，保留 SQLite 中已有的分集。
		committed := make(map[string]store.LocalItemWithEpisodes)
		changedEntries := func(entries []store.LocalItemWithEpisodes) []store.LocalItemWithEpisodes {
			changed := make([]store.LocalItemWithEpisodes, 0, len(entries))
			for _, entry := range entries {
				prev, wasCommitted := committed[entry.Item.ID]
				prevEps := existingEpsByID[entry.Item.ID]
				if wasCommitted {
					prevEps = prev.Episodes
				}
				sameEpisodes := reflect.DeepEqual(prevEps, entry.Episodes)
				if sameEpisodes && wasCommitted && reflect.DeepEqual(prev.Item, entry.Item) {
					continue
				}
				if sameEpisodes {
					entry.Episodes = nil
				}
				changed = append(changed, entry)
			}
			return changed
		}

		// 微批落库缓冲：扫描/刮削途中按条数（maxBatch）或时间（1s）合并为单事务提交，
		// 兼顾「边扫边看」实时性与极低 SQLite 写放大。
		type batchFlusher struct {
			ctx       context.Context
			mu        sync.Mutex
			maxBatch  int
			buf       map[string]store.LocalItemWithEpisodes
			lastFlush time.Time
		}
		newBatchFlusher := func(ctx context.Context, maxBatch int) *batchFlusher {
			return &batchFlusher{
				ctx: ctx, maxBatch: maxBatch, lastFlush: time.Now(),
				buf: make(map[string]store.LocalItemWithEpisodes, maxBatch),
			}
		}
		// 同一阶段按提交顺序更新快照。失败的批次留给最终保存重试。
		flushBatchLocked := func(bf *batchFlusher, force bool) {
			if len(bf.buf) == 0 || (!force && len(bf.buf) < bf.maxBatch && time.Since(bf.lastFlush) < time.Second) {
				return
			}
			chunk := make([]store.LocalItemWithEpisodes, 0, len(bf.buf))
			for _, entry := range bf.buf {
				chunk = append(chunk, entry)
			}
			clear(bf.buf)
			bf.lastFlush = time.Now()
			if err := a.store.UpsertLocalItemsBatchContext(bf.ctx, sourceID, changedEntries(chunk)); err != nil {
				if bf.ctx.Err() == nil {
					log.Printf("[AniKino][Scanner] 批量增量落库失败：%v", err)
				}
				return
			}
			for _, entry := range chunk {
				committed[entry.Item.ID] = entry
			}
		}
		flushBatch := func(bf *batchFlusher, force bool) {
			bf.mu.Lock()
			defer bf.mu.Unlock()
			flushBatchLocked(bf, force)
		}
		pushBatch := func(bf *batchFlusher, it model.MediaItem, eps []model.EpisodeItem) {
			if bf.ctx.Err() != nil {
				return
			}
			bf.mu.Lock()
			defer bf.mu.Unlock()
			bf.buf[it.ID] = store.LocalItemWithEpisodes{Item: it, Episodes: eps}
			flushBatchLocked(bf, false)
		}

		var (
			res     *local.ScanResult
			scanErr error
		)
		progressCb := func(scanned, items, episodes int, msg string) {
			a.publishScanProgress(makeProg("scanning", true, scanned, items, episodes, 0, 0, "", msg, ""), false)
		}
		// 扫描目录途中每发现一部作品即进入微批队列（已有刮削或锁定数据时保留原封面/元数据，不回退为空白），
		// 确保扫描大目录或 OpenList / WebDAV 远程目录时，无需等整个目录树扫完就能提前浏览和播放。
		scanFlusher := newBatchFlusher(scanCtx, 20)
		onDiscovered := func(it model.MediaItem, eps []model.EpisodeItem) {
			if len(eps) == 0 {
				return
			}
			if prev, ok := existingByID[it.ID]; ok {
				// 剧集组映射已可浏览，等待刮削结果后再决定是否替换旧索引。
				if prev.EpisodeGroupID != "" || it.EpisodeGroupID != "" {
					return
				}
				if prev.MetadataLocked || prev.ScrapeStatus == "scraped" {
					it = mergePreservedMetadata(prev, it)
					eps = mergePreservedEpisodes(existingEpsByID[it.ID], eps, false)
				}
			}
			pushBatch(scanFlusher, it, eps)
		}
		scanOpts := local.ScanOptions{
			IncludeUnscraped: enableScrape,
			OnItemDiscovered: onDiscovered,
		}
		switch src.Type {
		case model.SourceWebDAV, model.SourceOpenList:
			fsys, fsErr := mediafs.NewHTTPFS(*src)
			roots := src.LocalPaths
			if fsErr != nil {
				scanErr = fsErr
			} else if src.Type == model.SourceOpenList && len(roots) == 0 {
				scanErr = errors.New("请先在播放源配置中添加至少一个 OpenList 媒体目录")
			} else {
				if len(roots) == 0 {
					roots = []string{"/"}
				}
				res, scanErr = local.ScanFSWithOptions(scanCtx, &lineScanFS{FS: fsys, app: a, src: *src}, sourceID, src.Type, roots, scanOpts, progressCb)
			}
		case model.SourceSMB:
			smbFS, smbErr := mediafs.NewSMB(*src)
			if smbErr != nil {
				scanErr = smbErr
			} else {
				roots := src.LocalPaths
				if len(roots) == 0 {
					roots = []string{"/"}
				}
				res, scanErr = local.ScanFSWithOptions(scanCtx, smbFS, sourceID, model.SourceSMB, roots, scanOpts, progressCb)
				_ = smbFS.Close()
			}
		case model.SourceNFS:
			nfsFS, nfsErr := mediafs.NewNFS(*src)
			if nfsErr != nil {
				scanErr = nfsErr
			} else {
				roots := src.LocalPaths
				if len(roots) == 0 {
					roots = []string{"/"}
				}
				res, scanErr = local.ScanFSWithOptions(scanCtx, nfsFS, sourceID, model.SourceNFS, roots, scanOpts, progressCb)
				_ = nfsFS.Close()
			}
		default:
			res, scanErr = local.ScanDirsWithContext(scanCtx, sourceID, src.LocalPaths, scanOpts, progressCb)
		}

		if scanCtx.Err() != nil {
			finish(makeProg("canceled", false, 0, 0, 0, 0, 0, "", "已手动停止扫描", ""), "enumerate", "canceled")
			return
		}

		// 部分挂载点掉线时，其他根目录仍可能扫描到有效作品。
		scanStage := "enumerate"
		if scanErr == nil && len(res.Items) == 0 && len(prevItems) > 0 {
			scanStage = "validate_roots"
			preservedIndex = true
			scanErr = errors.New("未扫描到作品，已保留原索引，请检查挂载状态和 NFO 文件")
		}
		if scanErr == nil && len(src.LocalPaths) > 1 {
			scanErr = a.checkScannedRoots(sourceID, src.LocalPaths, res.Items)
			if scanErr != nil {
				scanStage = "validate_roots"
				preservedIndex = true
			}
		}
		if scanErr != nil {
			finish(makeProg("error", false, 0, 0, 0, 0, 0, "", "扫描失败", scanErr.Error()), scanStage, netproxy.DiagnosticError(scanErr))
			return
		}

		// 统一新旧 ID 后优先保留手动锁定数据，NFO 回写不能清除已下载的图片。
		preserveLocalIDs(res, existingEpsByID)
		dirCounts := map[string]int{}
		for i, it := range res.Items {
			dirCounts[it.DirPath]++
			prev, ok := existingByID[it.ID]
			if !ok {
				continue
			}
			// NFO 或文件名没有提供剧集组时，沿用库内绑定及其分集编号。
			if it.EpisodeGroupID == "" && prev.EpisodeGroupID != "" {
				it.EpisodeGroupID = prev.EpisodeGroupID
				if it.TMDBID <= 0 {
					it.TMDBID = prev.TMDBID
				}
				res.Items[i] = it
				res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID], true)
			}
			if prev.MetadataLocked {
				res.Items[i] = mergePreservedMetadata(prev, it)
				res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID], prev.EpisodeGroupID != "")
			} else if it.ScrapeStatus == "nfo" && it.TMDBID > 0 && it.TMDBID == prev.TMDBID {
				if it.PosterPath == "" {
					res.Items[i].PosterPath = prev.PosterPath
				}
				if it.BackdropPath == "" {
					res.Items[i].BackdropPath = prev.BackdropPath
				}
				res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID], false)
			}
		}
		keepPreviousGroup := make(map[string]bool)
		scrapeAuthFailed := false
		// 若开启在线刮削，对无 NFO 且未命中增量跳过的条目启动多线程 TMDB 刮削
		if onlyRewriteNFO && len(res.Items) > 0 {
			for i := range res.Items {
				if scanCtx.Err() != nil {
					break
				}
				it := res.Items[i]
				if prev, ok := existingByID[it.ID]; ok {
					res.Items[i] = mergePreservedMetadata(prev, it)
					res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID], prev.EpisodeGroupID != "")
					it = res.Items[i]
				}
				if it.MetadataLocked && !forceOpts.IncludeLocked {
					continue
				}
				fileStem, skipLocalWrite := resolveLocalWritePrefix(dirCounts[it.DirPath] > 1, it, res.Episodes[it.ID])
				if skipLocalWrite || it.DirPath == "" {
					continue
				}
				if err := scraper.WriteLocalNFOWithStem(it, fileStem); err != nil {
					scrapeFailures++
				} else {
					if it.MediaType == "series" {
						_ = scraper.WriteSeasonNFOs(it, res.Episodes[it.ID], nil)
						_ = scraper.WriteEpisodeNFOs(it, res.Episodes[it.ID])
					}
					scrapedMatched++
				}
			}
		} else if enableScrape && len(res.Items) > 0 {
			const notFoundCooldownSec = 7 * 24 * 3600
			nowSec := time.Now().Unix()

			var tasks []scraper.ScrapeTask
			var taskItemIdx []int
			for i := range res.Items {
				if scanCtx.Err() != nil {
					break
				}
				it := res.Items[i]
				fileStem, skipNFO := resolveLocalWritePrefix(dirCounts[it.DirPath] > 1, it, res.Episodes[it.ID])

				dirForceType := resolveLocalDirMediaType(it.DirPath, src)
				if dirForceType != "" && !it.MetadataLocked && it.ScrapeStatus != "nfo" {
					it.MediaType = dirForceType
					res.Items[i] = it
				}

				if forceOpts != nil {
					// 强制刮削模式：仅受 IncludeLocked 保护，忽略增量跳过与冷却期
					if it.MetadataLocked && !forceOpts.IncludeLocked {
						continue
					}
					if prev, ok := existingByID[it.ID]; ok {
						// 仅刷新图片时保留已有文字元数据与 TMDBID，便于直接按 TMDBID 重下图片
						if !forceOpts.OverwriteMetadata && forceOpts.OverwriteImages {
							it = mergePreservedMetadata(prev, it)
							res.Items[i] = it
							res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID], prev.EpisodeGroupID != "")
						} else if it.TMDBID <= 0 && prev.TMDBID > 0 {
							it.TMDBID = prev.TMDBID
						}
					}
					hint := res.ScrapeHints[it.ID]
					srcScrape := resolveSourceScrapeOptions(cfg, src)
					tasks = append(tasks, scraper.ScrapeTask{
						Item:                 it,
						ForceType:            dirForceType,
						SkipNFO:              skipNFO || (!forceOpts.OverwriteNFO && !srcScrape.writeNFO),
						SkipArtwork:          skipNFO,
						FileStemPrefix:       fileStem,
						ForceOverwriteNFO:    forceOpts.OverwriteNFO,
						ForceOverwriteImages: forceOpts.OverwriteImages,
						ImagesOnly:           !forceOpts.OverwriteMetadata && forceOpts.OverwriteImages,
						LockResult:           it.MetadataLocked,
						Episodes:             res.Episodes[it.ID],
						CleanTitle:           hint.CleanTitle,
						HintYear:             hint.HintYear,
						HintTMDBID:           hint.HintTMDBID,
						HintIMDbID:           hint.HintIMDbID,
						EpisodeGroupID:       it.EpisodeGroupID,
					})
					taskItemIdx = append(taskItemIdx, i)
					continue
				}

				// 常规扫描模式：
				// 1. 手动锁定条目无条件跳过
				if it.MetadataLocked {
					continue
				}
				// 若用户开启了写入本地 NFO 或预先下载图像，但作品目录内尚缺对应本地文件，则不可被增量跳过
				srcScrape := resolveSourceScrapeOptions(cfg, src)
				needLocalNFO := srcScrape.writeNFO && !skipNFO && it.DirPath != "" && it.ScrapeStatus != "nfo"
				posterInMediaDir := it.PosterPath != "" && it.DirPath != "" && filepath.Dir(filepath.Clean(it.PosterPath)) == filepath.Clean(it.DirPath)
				needLocalImages := srcScrape.writeNFO && srcScrape.downloadImages && !skipNFO && it.DirPath != "" && !posterInMediaDir

				// 2. 已有本地 NFO 且已具备海报图（且不缺本地目录海报）时直接跳过在线刮削
				if it.ScrapeStatus == "nfo" && it.PosterPath != "" && !needLocalImages {
					continue
				}
				// 3. 开启跳过已有元数据且指纹未变且不缺本地落盘文件时，直接复用旧元数据
				if !needLocalNFO && !needLocalImages {
					if prev, ok := existingByID[it.ID]; ok {
						if srcScrape.skipExisting && prev.Fingerprint != "" && prev.Fingerprint == it.Fingerprint {
							if (prev.ScrapeStatus == "scraped" && prev.PosterPath != "") ||
								(prev.ScrapeStatus == "not_found" && nowSec-prev.LastScrapedAt < notFoundCooldownSec) {
								res.Items[i] = mergePreservedMetadata(prev, it)
								res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID], prev.EpisodeGroupID != "")
								continue
							}
						}
					}
				}

				hint := res.ScrapeHints[it.ID]
				tasks = append(tasks, scraper.ScrapeTask{
					Item:           it,
					ForceType:      dirForceType,
					SkipNFO:        skipNFO || (it.ScrapeStatus == "nfo" && !needLocalNFO),
					SkipArtwork:    skipNFO,
					FileStemPrefix: fileStem,
					EpisodeGroupID: it.EpisodeGroupID,
					Episodes:       res.Episodes[it.ID],
					CleanTitle:     hint.CleanTitle,
					HintYear:       hint.HintYear,
					HintTMDBID:     hint.HintTMDBID,
					HintIMDbID:     hint.HintIMDbID,
				})
				taskItemIdx = append(taskItemIdx, i)
			}

			if len(tasks) > 0 {
				// 刷新扫描阶段尾部微批，确保所有骨架与复用条目在进入刮削前均已落盘可浏览
				flushBatch(scanFlusher, true)

				srcScrape := resolveSourceScrapeOptions(cfg, src)
				threads := srcScrape.threads
				eng := a.newScraperEngineForSource(cfg, src)
				rateDesc := ""
				if src.ScrapeDelayMs > 0 {
					if src.ScrapeDelayMs >= 1000 && src.ScrapeDelayMs%1000 == 0 {
						rateDesc = fmt.Sprintf(" · 流控 %ds", src.ScrapeDelayMs/1000)
					} else {
						rateDesc = fmt.Sprintf(" · 流控 %dms", src.ScrapeDelayMs)
					}
				}
				a.publishScanProgress(
					makeProg(
						"scraping",
						true,
						res.Scanned,
						len(res.Items),
						0,
						0,
						len(tasks),
						"",
						fmt.Sprintf("正在并行刮削 %d 部作品（%d 线程%s）...", len(tasks), threads, rateDesc),
						"",
					),
					true,
				)

				// 已完成的刮削结果独立提交，取消后不再执行最终全库更新和清理。
				scrapeFlusher := newBatchFlusher(context.Background(), 10)
				outcomes := eng.ScrapeBatchWithCallback(scanCtx, tasks, threads, func(k int, out scraper.ScrapeOutcome) {
					// 刮削结果经微批队列（每 10 部或每 1 秒单事务）增量落盘，前端刷新即可立即可见
					if out.Err != nil {
						return
					}
					idx := taskItemIdx[k]
					it := res.Items[idx]
					if prev, ok := existingByID[it.ID]; ok && !out.Matched && (prev.EpisodeGroupID != "" || it.EpisodeGroupID != "") {
						return
					}
					if prev, ok := existingByID[it.ID]; ok && !out.Matched && prev.ScrapeStatus == "scraped" {
						preserved := mergePreservedMetadata(prev, it)
						preserved.Fingerprint = ""
						preservedEps := mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID], false)
						pushBatch(scrapeFlusher, preserved, preservedEps)
						return
					}
					pushBatch(scrapeFlusher, out.Item, out.Episodes)
				}, func(done, total int, title string) {
					a.publishScanProgress(
						makeProg(
							"scraping",
							true,
							res.Scanned,
							len(res.Items),
							0,
							done,
							total,
							title,
							fmt.Sprintf("正在刮削 (%d/%d)：%s", done, total, title),
							"",
						),
						done == total,
					)
				})
				flushBatch(scrapeFlusher, true)
				for k, out := range outcomes {
					idx := taskItemIdx[k]
					if out.Err != nil {
						scrapeFailures++
						if errors.Is(out.Err, scraper.ErrInvalidAPIKey) {
							scrapeAuthFailed = true
						}
					}
					// 查询失败或暂时未命中时复用旧元数据，清空指纹供下次重试。
					it := res.Items[idx]
					if prev, ok := existingByID[it.ID]; ok && !out.Matched && (prev.EpisodeGroupID != "" || it.EpisodeGroupID != "") {
						// 使用原记录及分集映射，避免将文件名解析出的默认季号写回已绑定剧集组的作品。
						keepPreviousGroup[it.ID] = true
						if out.Err != nil {
							log.Printf("[AniKino][Scraper] 刮削 %q 失败，保留旧剧集组映射：%v", prev.Title, out.Err)
						}
						continue
					}
					if prev, ok := existingByID[it.ID]; ok && !out.Matched && prev.ScrapeStatus == "scraped" {
						res.Items[idx] = mergePreservedMetadata(prev, it)
						res.Items[idx].Fingerprint = ""
						res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID], false)
						if out.Err != nil {
							log.Printf("[AniKino] 刮削失败，保留旧元数据：%v", out.Err)
						}
						continue
					}
					if out.Err != nil {
						log.Printf("[AniKino][Scraper] 刮削 %q 失败：%v", out.Item.Title, out.Err)
						continue
					}
					res.Items[idx] = out.Item
					res.Episodes[out.Item.ID] = out.Episodes
					if out.Matched {
						scrapedMatched++
					}
				}
			}
		}

		flushBatch(scanFlusher, true)

		epCount := 0
		keepIDs := make(map[string]struct{}, len(res.Items))
		finalBatch := make([]store.LocalItemWithEpisodes, 0, len(res.Items))
		for _, it := range res.Items {
			keepIDs[it.ID] = struct{}{}
			if keepPreviousGroup[it.ID] {
				epCount += len(existingEpsByID[it.ID])
				continue
			}
			eps := res.Episodes[it.ID]
			epCount += len(eps)
			finalBatch = append(finalBatch, store.LocalItemWithEpisodes{Item: it, Episodes: eps})
		}
		a.publishScanProgress(makeProg("saving", true, res.Scanned, len(res.Items), epCount, len(res.Items), len(res.Items), "", "正在保存媒体库索引...", ""), true)

		// 取消期间不再用目录扫描快照覆盖已完成的刮削，也不执行过期分集清理。
		saveStage := "write_index"
		saveErr := a.store.UpsertLocalItemsBatchContext(scanCtx, sourceID, changedEntries(finalBatch))
		if saveErr == nil {
			indexedItems, indexedEpisodes = len(res.Items), epCount
			saveStage = "prune_index"
			saveErr = a.store.PruneLocalItemsNotInContext(scanCtx, sourceID, keepIDs)
		}
		if scanCtx.Err() != nil {
			finish(makeProg("canceled", false, res.Scanned, len(res.Items), epCount, scrapedMatched, len(res.Items), "", "已停止扫描，保留已提交的结果", ""), saveStage, "canceled")
			return
		}
		if saveErr != nil {
			finish(makeProg("error", false, res.Scanned, len(res.Items), epCount, 0, 0, "", "保存媒体索引失败", saveErr.Error()), saveStage, netproxy.DiagnosticError(saveErr))
			return
		}
		if scrapeAuthFailed {
			msg := "TMDB API Key 无效或已过期，请前往「设置 → 刮削与媒体」检查"
			finish(makeProg("error", false, res.Scanned, len(res.Items), epCount, scrapedMatched, len(res.Items), "", msg, scraper.ErrInvalidAPIKey.Error()), "scrape", "invalid_api_key")
			return
		}
		msg := fmt.Sprintf("扫描完成，共入库 %d 部作品 / %d 集", len(res.Items), epCount)
		if scrapedMatched > 0 {
			msg = fmt.Sprintf("扫描完成，共入库 %d 部作品 / %d 集（新刮削 %d 部）", len(res.Items), epCount, scrapedMatched)
		}
		if scrapeFailures > 0 {
			msg += fmt.Sprintf("，%d 部刮削或写入失败", scrapeFailures)
		}
		finish(makeProg("done", false, res.Scanned, len(res.Items), epCount, len(res.Items), len(res.Items), "", msg, ""), "complete", "none")
	}()
	return nil
}

// publishScanProgress 更新内存中的扫描进度并向前端实时广播（运行中做 100ms 节流，阶段切换或终态立即推送）。
func (a *App) publishScanProgress(prog model.ScanProgress, forceEmit bool) {
	a.scanMu.Lock()
	if a.scanProgress == nil {
		a.scanProgress = make(map[string]model.ScanProgress)
	}
	if a.scanEmitAt == nil {
		a.scanEmitAt = make(map[string]time.Time)
	}
	prev := a.scanProgress[prog.SourceID]
	a.scanProgress[prog.SourceID] = prog
	now := time.Now()
	shouldEmit := forceEmit || !prog.Running || prev.Stage != prog.Stage || now.Sub(a.scanEmitAt[prog.SourceID]) >= 100*time.Millisecond
	if shouldEmit {
		a.scanEmitAt[prog.SourceID] = now
	}
	a.scanMu.Unlock()

	if !shouldEmit {
		return
	}
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		_ = scanProgressEvent.Emit(w, prog)
	}
	// 仅在任务从运行态切换到终态（done / error）时触发后台系统通知
	if prev.Running && !prog.Running {
		a.notifyScanCompleted(prog)
	}
	a.syncScanKeepRunning()
}

// ListScanProgresses 返回所有正在进行或最近结束的扫描/刮削进度快照（按更新时间倒序）。
func (a *App) ListScanProgresses() []model.ScanProgress {
	a.scanMu.Lock()
	out := make([]model.ScanProgress, 0, len(a.scanProgress))
	for _, p := range a.scanProgress {
		out = append(out, p)
	}
	a.scanMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Running != out[j].Running {
			return out[i].Running
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out
}

// CancelLocalScan 手动中止指定播放源正在执行的扫描或刮削任务（已刮削结果仍会安全保存）。
func (a *App) CancelLocalScan(sourceID string) error {
	a.scanMu.Lock()
	cancel, ok := a.scanCancels[sourceID]
	a.scanMu.Unlock()
	if !ok || cancel == nil {
		return errors.New("当前没有可停止的扫描任务")
	}
	cancel()
	return nil
}

func singleScrapeTimeout(delayMs, epCount int) time.Duration {
	timeout := 40 * time.Second
	if delayMs > 0 {
		// 估算搜索 + 详情 + 分季 + 海报/背景/单集封面请求次数，避免长流控间隔下提前超时
		estReqs := 8 + epCount
		if estReqs > 60 {
			estReqs = 60
		}
		need := time.Duration(estReqs*delayMs)*time.Millisecond + 30*time.Second
		if need > timeout {
			timeout = need
		}
		if timeout > 5*time.Minute {
			timeout = 5 * time.Minute
		}
	}
	return timeout
}

type resolvedScrapeOptions struct {
	language       string
	threads        int
	delayMs        int
	skipExisting   bool
	writeNFO       bool
	downloadImages bool
	maxBackdrops   int
}

// resolveSourceScrapeOptions 合并全局默认语言与单播放源独立刮削配置。
func resolveSourceScrapeOptions(cfg model.AppSettings, src *model.MediaSource) resolvedScrapeOptions {
	lang := strings.TrimSpace(cfg.TMDBLanguage)
	if lang == "" {
		lang = "zh-CN"
	}
	threads := scraper.ClampThreads(cfg.ScrapeThreads)
	maxBackdrops := cfg.ScrapeMaxBackdrops
	if maxBackdrops <= 0 {
		maxBackdrops = 3
	}
	out := resolvedScrapeOptions{
		language:       lang,
		threads:        threads,
		skipExisting:   cfg.ScrapeSkipExisting,
		writeNFO:       cfg.ScrapeWriteNFO,
		downloadImages: cfg.ScrapeWriteNFO && cfg.ScrapeDownloadImages,
		maxBackdrops:   maxBackdrops,
	}
	if src == nil {
		return out
	}
	if l := strings.TrimSpace(src.ScrapeLanguage); l != "" {
		out.language = l
	}
	if src.ScrapeThreads > 0 {
		out.threads = scraper.ClampThreads(src.ScrapeThreads)
	}
	out.delayMs = src.ScrapeDelayMs
	out.skipExisting = src.ScrapeSkipExisting
	if src.ScrapeMaxBackdrops > 0 {
		out.maxBackdrops = src.ScrapeMaxBackdrops
	}
	if src.Type == model.SourceLocal {
		out.writeNFO = src.ScrapeWriteNFO
		out.downloadImages = src.ScrapeWriteNFO && src.ScrapeDownloadImages
	} else {
		out.writeNFO = false
		out.downloadImages = false
	}
	return out
}

func (a *App) hasAnyScraperAvailable(cfg model.AppSettings) bool {
	if strings.TrimSpace(cfg.TMDBAPIKey) != "" {
		return true
	}
	return a.plugins != nil && len(a.plugins.ListEnabledScrapers()) > 0
}

func (a *App) hasAnyScraperAvailableForSource(cfg model.AppSettings, src *model.MediaSource) bool {
	if src == nil || len(src.ScrapeProviders) == 0 {
		return a.hasAnyScraperAvailable(cfg)
	}
	available := make(map[string]bool)
	if strings.TrimSpace(cfg.TMDBAPIKey) != "" {
		available["tmdb"] = true
	}
	if a.plugins != nil {
		for _, sp := range a.plugins.ListEnabledScrapers() {
			available[sp.ID()] = true
		}
	}
	for _, id := range src.ScrapeProviders {
		if available[strings.TrimSpace(id)] {
			return true
		}
	}
	return false
}

func (a *App) newScraperEngine(cfg model.AppSettings) *scraper.Engine {
	return a.newScraperEngineForSource(cfg, nil)
}

func (a *App) newScraperEngineForSource(cfg model.AppSettings, src *model.MediaSource) *scraper.Engine {
	opts := resolveSourceScrapeOptions(cfg, src)
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}

	available := make(map[string]scraper.MetadataProvider)
	defaultOrder := make([]string, 0, 4)

	if strings.TrimSpace(cfg.TMDBAPIKey) != "" {
		tmdbCli := scraper.NewClient(scraper.Config{
			APIKey:         cfg.TMDBAPIKey,
			Language:       opts.language,
			ProxyURL:       proxyURL,
			CacheDir:       a.paths.CacheDir,
			WriteNFO:       opts.writeNFO,
			DownloadImages: opts.downloadImages,
			MaxBackdrops:   opts.maxBackdrops,
			Threads:        opts.threads,
			RequestDelayMs: opts.delayMs,
		})
		available["tmdb"] = tmdbCli
		defaultOrder = append(defaultOrder, "tmdb")
	}

	if a.plugins != nil {
		applyOpts := scraper.ApplyOptions{
			Language:       opts.language,
			ProxyURL:       proxyURL,
			CacheDir:       a.paths.CacheDir,
			WriteNFO:       opts.writeNFO,
			DownloadImages: opts.downloadImages,
			MaxBackdrops:   opts.maxBackdrops,
			RequestDelayMs: opts.delayMs,
		}
		for _, sp := range a.plugins.ListEnabledScrapers() {
			id := sp.ID()
			available[id] = sp.Bind(applyOpts)
			defaultOrder = append(defaultOrder, id)
		}
	}

	ordered := make([]scraper.MetadataProvider, 0, len(available))
	seen := make(map[string]bool, len(available))

	// 若该播放源配置了独立刮削源与优先级，仅按该列表顺序启用与回退
	if src != nil && len(src.ScrapeProviders) > 0 {
		for _, id := range src.ScrapeProviders {
			id = strings.TrimSpace(id)
			if p, ok := available[id]; ok && !seen[id] {
				seen[id] = true
				ordered = append(ordered, p)
			}
		}
		return scraper.NewEngine(ordered...)
	}

	for _, id := range cfg.ScraperPriority {
		id = strings.TrimSpace(id)
		if p, ok := available[id]; ok && !seen[id] {
			seen[id] = true
			ordered = append(ordered, p)
		}
	}
	for _, id := range defaultOrder {
		if p, ok := available[id]; ok && !seen[id] {
			seen[id] = true
			ordered = append(ordered, p)
		}
	}
	return scraper.NewEngine(ordered...)
}

// ListScraperProviders 返回当前所有在线刮削源（内置 TMDB 与已启用的刮削插件），按全局优先级排序。
func (a *App) ListScraperProviders() []model.PluginScraperMeta {
	return a.ListScraperProvidersForSource("")
}

// ListScraperProvidersForSource 返回适用于指定媒体库的在线刮削源列表：
// 若该媒体库配置了独立刮削源与优先级，则将其专属源置顶排在最前，其余可用源紧随其后（方便手动识别时一键切换）。
func (a *App) ListScraperProvidersForSource(sourceID string) []model.PluginScraperMeta {
	cfg, _ := a.store.GetSettings()
	byID := make(map[string]model.PluginScraperMeta)
	defaultOrder := []string{"tmdb"}

	byID["tmdb"] = model.PluginScraperMeta{
		ID:          "tmdb",
		Name:        "TMDB（内置）",
		Description: "The Movie Database 官方元数据、剧照、ClearLogo 与剧集组支持",
		Builtin:     true,
		Configured:  strings.TrimSpace(cfg.TMDBAPIKey) != "",
	}
	if a.plugins != nil {
		for _, meta := range a.plugins.ListEnabledScraperMetas() {
			byID[meta.ID] = meta
			defaultOrder = append(defaultOrder, meta.ID)
		}
	}

	out := make([]model.PluginScraperMeta, 0, len(byID))
	seen := make(map[string]bool, len(byID))
	push := func(id string) {
		id = strings.TrimSpace(id)
		if m, ok := byID[id]; ok && !seen[id] {
			seen[id] = true
			out = append(out, m)
		}
	}

	if sid := strings.TrimSpace(sourceID); sid != "" {
		if src, err := a.store.GetSource(sid); err == nil && src != nil && len(src.ScrapeProviders) > 0 {
			for _, id := range src.ScrapeProviders {
				push(id)
			}
		}
	}
	for _, id := range cfg.ScraperPriority {
		push(id)
	}
	for _, id := range defaultOrder {
		push(id)
	}
	return out
}

// preserveLocalIDs 路径唯一匹配时沿用历史作品和单集 ID，兼容旧版无 NFO 索引。
func preserveLocalIDs(res *local.ScanResult, old map[string][]model.EpisodeItem) {
	owners := map[string]string{}
	used := map[string]bool{}
	for id, eps := range old {
		for _, ep := range eps {
			owners[ep.FilePath] = id
		}
	}
	for _, it := range res.Items {
		used[it.ID] = true
	}
	for i, it := range res.Items {
		eps := res.Episodes[it.ID]
		var id string
		for _, ep := range eps {
			prev := owners[ep.FilePath]
			if prev == "" {
				continue
			}
			if id != "" && id != prev {
				id = ""
				break
			}
			id = prev
		}
		if id == "" || used[id] {
			continue
		}
		used[id] = true
		res.Items[i].ID = id
		res.ScrapeHints[id] = res.ScrapeHints[it.ID]
		delete(res.ScrapeHints, it.ID)
		// 扫描微批可能仍引用原分集，复制后再调整 ID，保留已提交快照。
		eps = slices.Clone(eps)
		for j := range eps {
			eps[j].ItemID = id
			eps[j].ID = local.EpisodeID(id, eps[j].FilePath)
		}
		res.Episodes[id] = eps
		delete(res.Episodes, it.ID)
	}
}

// mergePreservedMetadata 保留已识别资料，同时更新文件统计。
func mergePreservedMetadata(prev, scanned model.MediaItem) model.MediaItem {
	merged := prev
	merged.DirPath = scanned.DirPath
	merged.EpisodeCount = scanned.EpisodeCount
	if scanned.TotalEpisodes > merged.TotalEpisodes {
		merged.TotalEpisodes = scanned.TotalEpisodes
	}
	merged.Fingerprint = scanned.Fingerprint
	if merged.PosterPath == "" {
		merged.PosterPath = scanned.PosterPath
	}
	if merged.BackdropPath == "" {
		merged.BackdropPath = scanned.BackdropPath
	}
	if merged.LogoPath == "" {
		merged.LogoPath = scanned.LogoPath
	}
	if merged.EpisodeGroupID == "" && scanned.EpisodeGroupID != "" {
		merged.EpisodeGroupID = scanned.EpisodeGroupID
	}
	return merged
}

// mergePreservedEpisodes 按文件路径恢复旧分集元数据，需要时沿用剧集组映射的季号和集号。
func mergePreservedEpisodes(prevEps, scannedEps []model.EpisodeItem, preserveGroupNumbers bool) []model.EpisodeItem {
	if len(prevEps) == 0 {
		return scannedEps
	}
	byPath := make(map[string]model.EpisodeItem, len(prevEps))
	for _, ep := range prevEps {
		byPath[ep.FilePath] = ep
	}
	out := make([]model.EpisodeItem, len(scannedEps))
	for i, ep := range scannedEps {
		if old, ok := byPath[ep.FilePath]; ok {
			if preserveGroupNumbers {
				ep.Season = old.Season
				ep.Episode = old.Episode
			}
			if old.EpisodeTitle != "" {
				ep.EpisodeTitle = old.EpisodeTitle
			}
			if old.Overview != "" {
				ep.Overview = old.Overview
			}
			if old.Aired != "" {
				ep.Aired = old.Aired
			}
			if old.Runtime != "" {
				ep.Runtime = old.Runtime
			}
			if old.SeasonTitle != "" {
				ep.SeasonTitle = old.SeasonTitle
			}
			if ep.ThumbPath == "" && old.ThumbPath != "" {
				ep.ThumbPath = old.ThumbPath
			}
		}
		out[i] = ep
	}
	return out
}

// SearchScraperCandidates 在指定刮削源（留空按优先级自动选择）中搜索候选作品。
func (a *App) SearchScraperCandidates(providerID, query, mediaType string, year int) ([]model.TMDBSearchResult, error) {
	cfg, err := a.store.GetSettings()
	if err != nil {
		return nil, err
	}
	if !a.hasAnyScraperAvailable(cfg) {
		return nil, errors.New("请先在「设置 → 刮削与媒体」中配置 TMDB API Key，或在插件商店启用刮削插件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return a.newScraperEngine(cfg).SearchWithProvider(ctx, strings.TrimSpace(providerID), query, mediaType, year)
}

// ListTMDBEpisodeGroups 查询指定 TMDB 剧集的可用剧集组列表（如 TV 顺序 / DVD 顺序 / 绝对集数 / 篇章分季）。
func (a *App) ListTMDBEpisodeGroups(tmdbID int) ([]model.TMDBEpisodeGroup, error) {
	if tmdbID <= 0 {
		return []model.TMDBEpisodeGroup{}, nil
	}
	cfg, err := a.store.GetSettings()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.TMDBAPIKey) == "" {
		return []model.TMDBEpisodeGroup{}, nil
	}
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}
	cli := scraper.NewClient(scraper.Config{
		APIKey:   cfg.TMDBAPIKey,
		Language: cfg.TMDBLanguage,
		ProxyURL: proxyURL,
		CacheDir: a.paths.CacheDir,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return cli.ListTVEpisodeGroups(ctx, tmdbID)
}

// ManualScrapeLocalItem 按用户指定的 TMDB ID（及可选剧集组 ID）重新刮削单个本地条目并自动锁定元数据。
func (a *App) ManualScrapeLocalItem(sourceID, itemID string, tmdbID int, mediaType, episodeGroupID string, writeNFO bool) (model.PlayDetail, error) {
	if tmdbID <= 0 {
		return model.PlayDetail{}, errors.New("无效的 TMDB ID")
	}
	return a.ManualScrapeLocalItemWithProvider(sourceID, itemID, "tmdb", strconv.Itoa(tmdbID), mediaType, episodeGroupID, writeNFO)
}

// ManualScrapeLocalItemWithProvider 按用户指定的刮削源（"tmdb" 或刮削插件 ID）与外部 ID 重新刮削单个本地条目并自动锁定元数据。
func (a *App) ManualScrapeLocalItemWithProvider(sourceID, itemID, providerID, externalID, mediaType, episodeGroupID string, writeNFO bool) (model.PlayDetail, error) {
	prov := strings.TrimSpace(providerID)
	extID := strings.TrimSpace(externalID)
	if extID == "" {
		return model.PlayDetail{}, errors.New("无效的条目 ID")
	}
	cfg, err := a.store.GetSettings()
	if err != nil {
		return model.PlayDetail{}, err
	}
	if !a.hasAnyScraperAvailable(cfg) {
		return model.PlayDetail{}, errors.New("请先在「设置 → 刮削与媒体」中配置 TMDB API Key，或在插件商店启用刮削插件")
	}
	if prov == "tmdb" && strings.TrimSpace(cfg.TMDBAPIKey) == "" {
		return model.PlayDetail{}, errors.New("请先在「设置 → 刮削与媒体」中配置 TMDB API Key")
	}
	item, err := a.store.GetLocalItem(itemID)
	if err != nil || item == nil {
		return model.PlayDetail{}, fmt.Errorf("未找到本地媒体条目：%w", err)
	}
	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return model.PlayDetail{}, err
	}
	// 手动识别严格遵循本次勾选，同时支持平铺多电影共享目录按 <视频名> 前缀写入 NFO 与图像。
	cfg.ScrapeWriteNFO = writeNFO
	sharedDir := false
	if all, listErr := a.store.ListLocalItems(item.SourceID); listErr == nil {
		for _, other := range all {
			if other.ID != item.ID && other.DirPath == item.DirPath {
				sharedDir = true
				break
			}
		}
	}
	fileStem, skipLocalWrite := resolveLocalWritePrefix(sharedDir, *item, eps)
	if writeNFO && skipLocalWrite {
		return model.PlayDetail{}, errors.New("多部作品共用目录且无法区分文件名前缀，请取消写入 NFO 后重试")
	}
	egID := strings.TrimSpace(episodeGroupID)
	src, _ := a.store.GetSource(item.SourceID)
	var srcForScrape *model.MediaSource
	delayMs := 0
	if src != nil {
		cp := *src
		cp.ScrapeWriteNFO = writeNFO
		// 手动识别已通过 HintProviderID 显式指定刮削源，放行全部可用源以便跨源纠偏
		cp.ScrapeProviders = nil
		srcForScrape = &cp
		delayMs = src.ScrapeDelayMs
	}
	hintTMDB := 0
	if prov == "" || prov == "tmdb" {
		hintTMDB, _ = strconv.Atoi(extID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), singleScrapeTimeout(delayMs, len(eps)))
	defer cancel()
	out := a.newScraperEngineForSource(cfg, srcForScrape).ScrapeOne(ctx, scraper.ScrapeTask{
		Item:              *item,
		Episodes:          eps,
		HintProviderID:    prov,
		HintExternalID:    extID,
		HintTMDBID:        hintTMDB,
		EpisodeGroupID:    egID,
		ClearEpisodeGroup: egID == "",
		ForceType:         mediaType,
		SkipNFO:           !writeNFO || skipLocalWrite,
		SkipArtwork:       skipLocalWrite,
		FileStemPrefix:    fileStem,
		LockResult:        true,
	})
	if out.Err != nil {
		return model.PlayDetail{}, out.Err
	}
	if !out.Matched {
		return model.PlayDetail{}, errors.New("所选刮削源未返回匹配的作品")
	}
	if err := a.store.UpsertLocalItemWithEpisodes(item.SourceID, out.Item, out.Episodes); err != nil {
		return model.PlayDetail{}, err
	}
	return a.GetPlayDetail(sourceID, itemID)
}

// GetRelatedItems 获取指定作品所属的系列/合集（Collection）以及相似/相关推荐列表（兼容所有播放源）。
func (a *App) GetRelatedItems(sourceID, itemID string) (model.RelatedMedia, error) {
	out := model.RelatedMedia{
		CollectionItems: []model.MediaItem{},
		SimilarItems:    []model.MediaItem{},
	}

	src, sErr := a.store.GetSource(sourceID)
	if sErr != nil || src == nil || !a.isSourceVisible(*src) {
		return out, nil
	}

	var cur model.MediaItem
	isLocal := isLocalIndexedSource(src.Type)
	if isLocal {
		// 本地索引源直接查主记录，避免重复查全部分集与扫描目录
		localItem, err := a.store.GetLocalItem(itemID)
		if err != nil || localItem == nil {
			return out, nil
		}
		cur = *localItem
		cur.SourceType = src.Type
	} else {
		detail, err := a.GetPlayDetail(sourceID, itemID)
		if err != nil {
			return out, nil
		}
		cur = detail.Item
	}
	out.CollectionName = strings.TrimSpace(cur.Collection)

	seenInCollection := map[string]bool{cur.ID: true}
	// 按来源读取有界的推荐候选。ANI-RSS 的订阅接口是唯一允许整批读取的来源。
	var fallbackItems []model.MediaItem
	switch {
	case isLocal:
		if out.CollectionName != "" {
			page, err := a.store.QueryLocalShelf(*src, "", "year", true, 0, 25, model.ShelfFilter{Collection: out.CollectionName})
			if err == nil {
				for _, item := range page.Items {
					if item.ID != cur.ID {
						out.CollectionItems = append(out.CollectionItems, item)
						seenInCollection[item.ID] = true
						if len(out.CollectionItems) == 24 {
							break
						}
					}
				}
			}
		}
		out.SimilarItems, _ = a.store.ListIndexedSimilarItems(*src, cur, 12)
	case src.Type == model.SourceAniRSS:
		fallbackItems, _, _ = requestWithSourceLine(a, *src, 8*time.Second, a.anirss.ListItems)
	}
	// 1. 仅当当前作品存在合集名时，组装同系列作品列表
	if out.CollectionName != "" && len(fallbackItems) > 0 {
		for _, it := range fallbackItems {
			if it.ID == cur.ID {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(it.Collection), out.CollectionName) {
				out.CollectionItems = append(out.CollectionItems, it)
				seenInCollection[it.ID] = true
			}
		}
		sort.SliceStable(out.CollectionItems, func(i, j int) bool {
			if out.CollectionItems[i].Year != out.CollectionItems[j].Year {
				return out.CollectionItems[i].Year < out.CollectionItems[j].Year
			}
			return out.CollectionItems[i].Title < out.CollectionItems[j].Title
		})
	}

	// 2. Emby / Jellyfin 优先调用服务端原生相似推荐接口（若无合集名且命中，彻底省去全库 ListItems 请求）
	if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
		sim, _, simErr := requestWithSourceLine(a, *src, 10*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
			return a.emby.ListSimilar(ctx, candidate, itemID, 14)
		})
		if simErr == nil && len(sim) > 0 {
			for _, it := range sim {
				if seenInCollection[it.ID] {
					continue
				}
				out.SimilarItems = append(out.SimilarItems, it)
				if len(out.SimilarItems) >= 12 {
					break
				}
			}
		}
	}

	if src.Type == model.SourcePlex {
		sim, _, _ := requestWithSourceLine(a, *src, 10*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
			return a.plex.ListSimilar(ctx, candidate, itemID, 12)
		})
		out.SimilarItems = append(out.SimilarItems, sim...)
	}

	if len(out.SimilarItems) == 0 && !isLocal && a.registry != nil {
		if provider, err := a.registry.Get(src.Type); err == nil {
			if adapter, ok := provider.(interface {
				HasCapability(string) bool
				ListSimilar(context.Context, model.MediaSource, string, int) ([]model.MediaItem, error)
			}); ok && adapter.HasCapability("similarItems") {
				items, _, _ := requestWithSourceLine(a, *src, 10*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
					return adapter.ListSimilar(ctx, candidate, itemID, 12)
				})
				out.SimilarItems = append(out.SimilarItems, items...)
			}
		}
	}

	// 3. 若服务端未返回或非 Emby/Jellyfin 源，基于类型重合度 + 同导演/演职员 + 评分计算库内相关推荐
	if len(out.SimilarItems) == 0 && len(fallbackItems) > 0 {
		items := fallbackItems
		if len(items) > 1 {
			curGenres := map[string]bool{}
			for _, g := range cur.Genres {
				if g != "" {
					curGenres[strings.ToLower(g)] = true
				}
			}
			curActors := map[string]bool{}
			for _, act := range cur.Actors {
				if act.Name != "" {
					curActors[strings.ToLower(act.Name)] = true
				}
			}
			type scoredItem struct {
				item  model.MediaItem
				score float64
			}
			var cands []scoredItem
			for _, it := range items {
				if seenInCollection[it.ID] {
					continue
				}
				sc := 0.0
				if it.MediaType == cur.MediaType {
					sc += 2.0
				}
				if cur.Director != "" && strings.EqualFold(cur.Director, it.Director) {
					sc += 8.0
				}
				for _, g := range it.Genres {
					if curGenres[strings.ToLower(g)] {
						sc += 3.0
					}
				}
				for _, act := range it.Actors {
					if curActors[strings.ToLower(act.Name)] {
						sc += 2.5
					}
				}
				if sc <= 2.0 {
					continue
				}
				sc += it.Rating * 0.2
				cands = append(cands, scoredItem{item: it, score: sc})
			}
			sort.SliceStable(cands, func(i, j int) bool {
				return cands[i].score > cands[j].score
			})
			for _, c := range cands {
				out.SimilarItems = append(out.SimilarItems, c.item)
				if len(out.SimilarItems) >= 12 {
					break
				}
			}
		}
	}

	// 本地源仅对最终返回的合集与相似推荐卡片补全图片 URL
	if isLocal {
		for i := range out.CollectionItems {
			a.hydrateItemURLs(&out.CollectionItems[i])
		}
		for i := range out.SimilarItems {
			a.hydrateItemURLs(&out.SimilarItems[i])
		}
	}

	return out, nil
}

// checkScannedRoots 拒绝用空结果覆盖曾经有作品的根目录。
func (a *App) checkScannedRoots(sourceID string, roots []string, items []model.MediaItem) error {
	found := make(map[int]bool)
	for _, it := range items {
		found[matchLocalRootIndex(it.DirPath, roots)] = true
	}
	if len(found) == len(roots) {
		return nil
	}
	old, err := a.store.ListLocalItems(sourceID)
	if err != nil {
		return err
	}
	for _, it := range old {
		if i := matchLocalRootIndex(it.DirPath, roots); i >= 0 && !found[i] {
			return fmt.Errorf("目录 %s 未扫描到原有作品，已保留索引，请检查挂载状态", roots[i])
		}
	}
	return nil
}

// resolveLocalDirMediaType 根据播放源为各根目录配置的媒体类型（movie/series）返回该作品的强制刮削类型（空=自动）。
func resolveLocalDirMediaType(itemDir string, src *model.MediaSource) string {
	if src == nil || len(src.LocalPathTypes) == 0 || len(src.LocalPaths) == 0 || strings.TrimSpace(itemDir) == "" {
		return ""
	}
	idx := matchLocalRootIndex(itemDir, src.LocalPaths)
	if idx < 0 || idx >= len(src.LocalPaths) {
		return ""
	}
	mt := strings.TrimSpace(src.LocalPathTypes[src.LocalPaths[idx]])
	if mt == model.MediaMovie || mt == model.MediaSeries {
		return mt
	}
	return ""
}

// GetScanProgress 获取指定播放源的扫描进度。
func (a *App) GetScanProgress(sourceID string) model.ScanProgress {
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	if p, ok := a.scanProgress[sourceID]; ok {
		return p
	}
	return model.ScanProgress{SourceID: sourceID}
}

// ---- 媒体库与详情 ----
