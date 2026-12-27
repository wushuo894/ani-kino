package local

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

var (
	videoExts = map[string]bool{
		".mkv": true, ".mp4": true, ".webm": true, ".mov": true,
		".avi": true, ".ts": true, ".m2ts": true, ".flv": true, ".m4v": true,
		".strm": true, ".iso": true,
	}
	subExts = map[string]bool{
		".ass": true, ".ssa": true, ".srt": true, ".sup": true, ".vtt": true,
	}
	imageExts = []string{".jpg", ".jpeg", ".png", ".webp"}
	reSxxExx  = regexp.MustCompile(`(?i)S(\d{1,2})\s*E(\d{1,3}(?:\.\d+)?)`)
	reSeason  = regexp.MustCompile(`(?i)(?:season|specials|s)\s*(\d{1,2})`)
)

// tvshowNFO 兼容 Kodi / Emby / ani-rss 写入的剧集主 NFO。
type tvshowNFO struct {
	TMDBID        string `xml:"tmdbid"`
	TMDBEGID      string `xml:"tmdbegid"`
	BangumiID     string `xml:"bangumiid"`
	Title         string `xml:"title"`
	OriginalTitle string `xml:"originaltitle"`
	Plot          string `xml:"plot"`
	Rating        string `xml:"rating"`
	Ratings       []struct {
		Value string `xml:"value"`
	} `xml:"ratings>rating"`
	Year        string   `xml:"year"`
	Premiered   string   `xml:"premiered"`
	ReleaseDate string   `xml:"releasedate"`
	Runtime     string   `xml:"runtime"`
	Genres      []string `xml:"genre"`
	Set         struct {
		Name string `xml:"name"`
	} `xml:"set"`
	Actors []struct {
		Name  string `xml:"name"`
		Role  string `xml:"role"`
		Thumb string `xml:"thumb"`
		Type  string `xml:"type"`
	} `xml:"actor"`
}

// episodeNFO 单集 NFO。
type episodeNFO struct {
	Title   string `xml:"title"`
	Plot    string `xml:"plot"`
	Season  string `xml:"season"`
	Episode string `xml:"episode"`
	Aired   string `xml:"aired"`
	Runtime string `xml:"runtime"`
}

// seasonNFO 季 NFO。
type seasonNFO struct {
	Title        string `xml:"title"`
	SeasonNumber string `xml:"seasonnumber"`
}

// ScrapeHint 保存待在线刮削条目的清洗后搜索线索。
type ScrapeHint struct {
	CleanTitle string
	HintYear   int
	HintTMDBID int
	HintIMDbID string
	HasNFO     bool
}

// ScanOptions 控制本地目录扫描行为。
type ScanOptions struct {
	IncludeUnscraped bool                                                      // 是否将无 .nfo 的本地视频/目录纳入结果供在线刮削
	OnItemDiscovered func(item model.MediaItem, eps []model.EpisodeItem)       // 每扫出一部作品立即回调，便于扫描途中提前落库浏览与播放
}

// ScanResult 保存一次本地目录扫描的完整产出。
type ScanResult struct {
	Items       []model.MediaItem
	Episodes    map[string][]model.EpisodeItem
	ScrapeHints map[string]ScrapeHint
	Scanned     int
}

// ScanDirs 扫描本地播放源配置的所有根目录（默认仅扫描已有 NFO 的已刮削目录）。
func ScanDirs(sourceID string, rootDirs []string, onProgress func(scanned, items, episodes int, msg string)) (*ScanResult, error) {
	return ScanDirsWithOptions(sourceID, rootDirs, ScanOptions{}, onProgress)
}

// ScanDirsWithOptions 扫描本地播放源配置的所有根目录；当 IncludeUnscraped=true 时支持透明穿透任意多层分组目录（如 A/阿凡达、2021/阿凡达）并识别无 NFO 作品供在线刮削。
func ScanDirsWithOptions(sourceID string, rootDirs []string, opts ScanOptions, onProgress func(scanned, items, episodes int, msg string)) (*ScanResult, error) {
	return ScanDirsWithContext(context.Background(), sourceID, rootDirs, opts, onProgress)
}

// ScanDirsWithContext 支持中止目录扫描，取消时不返回可用于清理旧索引的部分结果。
func ScanDirsWithContext(ctx context.Context, sourceID string, rootDirs []string, opts ScanOptions, onProgress func(scanned, items, episodes int, msg string)) (*ScanResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res := &ScanResult{
		Items:       make([]model.MediaItem, 0),
		Episodes:    make(map[string][]model.EpisodeItem),
		ScrapeHints: make(map[string]ScrapeHint),
	}
	visitedMediaDirs := map[string]bool{}
	totalEps := 0
	var validRoots []string
	var inaccessibleRoots []string

	// 先校验所有配置的根目录：NAS 断开、移动硬盘拔出或无读取权限时中止扫描，避免清空已有媒体库索引
	for _, root := range rootDirs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		info, err := os.Stat(root)
		if err != nil {
			inaccessibleRoots = append(inaccessibleRoots, fmt.Sprintf("%s（%v）", root, err))
			continue
		}
		if !info.IsDir() {
			inaccessibleRoots = append(inaccessibleRoots, fmt.Sprintf("%s（不是目录）", root))
			continue
		}
		if _, err := os.ReadDir(root); err != nil {
			inaccessibleRoots = append(inaccessibleRoots, fmt.Sprintf("%s（无权限或不可读：%v）", root, err))
			continue
		}
		validRoots = append(validRoots, root)
	}

	if len(inaccessibleRoots) > 0 {
		return nil, fmt.Errorf("以下目录无法访问，已中止扫描以保护现有媒体库索引：%s", strings.Join(inaccessibleRoots, "；"))
	}
	if len(validRoots) == 0 {
		return nil, fmt.Errorf("未配置有效的本地扫描目录")
	}

	// 任一目录读取失败都不能用部分结果替换完整索引。
	for _, root := range validRoots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if walkErr != nil {
				return walkErr
			}
			if !d.IsDir() {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") || name == "@eaDir" || name == "#recycle" ||
				strings.EqualFold(name, "subs") || strings.EqualFold(name, "subtitles") || name == "字幕" {
				return filepath.SkipDir
			}
			res.Scanned++

			// 1. 优先识别番剧 / 剧集目录（包含 tvshow.nfo）
			tvNFOPath := filepath.Join(path, "tvshow.nfo")
			hasSeries, err := metadataExists(tvNFOPath)
			if err != nil {
				return err
			}
			if hasSeries && !visitedMediaDirs[path] {
				visitedMediaDirs[path] = true
				item, eps, err := parseSeriesDir(ctx, sourceID, path, tvNFOPath)
				if err != nil {
					return err
				}
				if item != nil && len(eps) > 0 {
					item.ScrapeStatus = "nfo"
					item.Fingerprint = computeItemFingerprint(eps)
					res.Items = append(res.Items, *item)
					res.Episodes[item.ID] = eps
					res.ScrapeHints[item.ID] = ScrapeHint{CleanTitle: item.Title, HintYear: item.Year, HasNFO: true}
					totalEps += len(eps)
					if opts.OnItemDiscovered != nil {
						opts.OnItemDiscovered(*item, eps)
					}
					if onProgress != nil {
						onProgress(res.Scanned, len(res.Items), totalEps, "正在扫描："+item.Title)
					}
				}
				return filepath.SkipDir
			}

			// 2. 识别电影 / 剧场版目录（包含 movie.nfo 或与视频同名的 .nfo）
			if !visitedMediaDirs[path] {
				item, eps, err := parseMovieDir(ctx, sourceID, path)
				if err != nil {
					return err
				}
				if item != nil && len(eps) > 0 {
					visitedMediaDirs[path] = true
					item.ScrapeStatus = "nfo"
					item.Fingerprint = computeItemFingerprint(eps)
					res.Items = append(res.Items, *item)
					res.Episodes[item.ID] = eps
					res.ScrapeHints[item.ID] = ScrapeHint{CleanTitle: item.Title, HintYear: item.Year, HasNFO: true}
					totalEps += len(eps)
					if opts.OnItemDiscovered != nil {
						opts.OnItemDiscovered(*item, eps)
					}
					if onProgress != nil {
						onProgress(res.Scanned, len(res.Items), totalEps, "正在扫描："+item.Title)
					}
					if IsGroupingDirName(name) {
						return nil
					}
					return filepath.SkipDir
				}
			}

			// 3. 当开启在线刮削时，对无 NFO 目录执行容器透明穿透与电影/剧集边界识别
			if opts.IncludeUnscraped && !visitedMediaDirs[path] {
				unItems, unEps, unHints, skipDir, err := parseUnscrapedDir(ctx, sourceID, path)
				if err != nil {
					return err
				}
				if len(unItems) > 0 {
					if skipDir {
						visitedMediaDirs[path] = true
					}
					for _, it := range unItems {
						if err := ctx.Err(); err != nil {
							return err
						}
						eps := unEps[it.ID]
						res.Items = append(res.Items, it)
						res.Episodes[it.ID] = eps
						if h, ok := unHints[it.ID]; ok {
							res.ScrapeHints[it.ID] = h
						}
						totalEps += len(eps)
						if opts.OnItemDiscovered != nil {
							opts.OnItemDiscovered(it, eps)
						}
						if onProgress != nil {
							onProgress(res.Scanned, len(res.Items), totalEps, "正在识别："+it.Title)
						}
					}
					if skipDir {
						return filepath.SkipDir
					}
				}
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("扫描不完整，已保留原媒体库：%w", err)
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

// metadataExists 仅把不存在的元数据当作未刮削，权限和 I/O 错误向上传递。
func metadataExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !info.IsDir(), nil
}

// parseSeriesDir 收集剧集，遍历失败时丢弃本次不完整结果。
func parseSeriesDir(ctx context.Context, sourceID, dirPath, nfoPath string) (*model.MediaItem, []model.EpisodeItem, error) {
	var meta tvshowNFO
	if err := readXMLFile(nfoPath, &meta); err != nil {
		return nil, nil, fmt.Errorf("无法解析 %s：%w", nfoPath, err)
	}

	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = filepath.Base(dirPath)
	}

	itemID := hashID(sourceID, dirPath)
	item := &model.MediaItem{
		ID:            itemID,
		SourceID:      sourceID,
		SourceType:    model.SourceLocal,
		MediaType:     model.MediaSeries,
		Title:          title,
		OriginalTitle:  strings.TrimSpace(meta.OriginalTitle),
		TMDBID:         parseInt(meta.TMDBID),
		BangumiID:      parseInt(meta.BangumiID),
		EpisodeGroupID: strings.TrimSpace(meta.TMDBEGID),
		Plot:           strings.TrimSpace(meta.Plot),
		Rating:        parseRating(meta),
		Year:          parseInt(meta.Year),
		Premiered:     firstNonEmpty(strings.TrimSpace(meta.Premiered), strings.TrimSpace(meta.ReleaseDate)),
		Runtime:       parsePositiveInt(meta.Runtime),
		Genres:        cleanSlice(meta.Genres),
		Collection:    strings.TrimSpace(meta.Set.Name),
		Actors:        parseActors(meta),
		DirPath:       dirPath,
		PosterPath:    findArtwork(dirPath, []string{"poster", "folder", "cover"}),
		BackdropPath:  findArtwork(dirPath, []string{"fanart", "backdrop", "background"}),
		LogoPath:      findArtwork(dirPath, []string{"clearlogo", "logo"}),
		UpdatedAt:     time.Now().UnixMilli(),
	}
	if item.Year == 0 && len(item.Premiered) >= 4 {
		item.Year = parseInt(item.Premiered[:4])
	}

	// 收集当前目录与子目录（如 Season 01 / Specials）中的视频文件
	seasonTitles := map[int]string{}
	eps := make([]model.EpisodeItem, 0)
	walkErr := filepath.WalkDir(dirPath, func(p string, d fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dirPath && (strings.HasPrefix(d.Name(), ".") || d.Name() == "@eaDir") {
				return filepath.SkipDir
			}
			snfo := filepath.Join(p, "season.nfo")
			if fileExists(snfo) {
				var sm seasonNFO
				if readXMLFile(snfo, &sm) == nil && strings.TrimSpace(sm.Title) != "" {
					if rawNum := strings.TrimSpace(sm.SeasonNumber); rawNum != "" {
						if sn, convErr := strconv.Atoi(rawNum); convErr == nil && sn >= 0 {
							seasonTitles[sn] = strings.TrimSpace(sm.Title)
						}
					} else if sn, ok := ParseSeasonDirName(d.Name()); ok && sn >= 0 {
						seasonTitles[sn] = strings.TrimSpace(sm.Title)
					}
				}
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if !videoExts[ext] {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return statErr
		}
		ep := buildEpisode(itemID, dirPath, p, info, seasonTitles)
		eps = append(eps, ep)
		return nil
	})

	if walkErr != nil {
		return nil, nil, walkErr
	}
	sort.Slice(eps, func(i, j int) bool {
		if eps[i].Season != eps[j].Season {
			return eps[i].Season < eps[j].Season
		}
		if eps[i].Episode != eps[j].Episode {
			return eps[i].Episode < eps[j].Episode
		}
		return eps[i].FileName < eps[j].FileName
	})

	item.EpisodeCount = len(eps)
	item.TotalEpisodes = len(eps)
	return item, eps, nil
}

// parseMovieDir 区分未刮削目录和读盘失败，后者须中止本次扫描。
func parseMovieDir(ctx context.Context, sourceID, dirPath string) (*model.MediaItem, []model.EpisodeItem, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, nil, err
	}

	videos := make([]os.DirEntry, 0)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if entry.IsDir() {
			continue
		}
		if videoExts[strings.ToLower(filepath.Ext(entry.Name()))] {
			videos = append(videos, entry)
		}
	}
	if len(videos) == 0 {
		return nil, nil, nil
	}
	// 若目录内直接平铺了多部不同电影（而非同一部电影的多版本），交由情况 D 逐文件拆分并各自读取同名 .nfo
	if len(videos) > 1 {
		vNames := make([]string, 0, len(videos))
		for _, v := range videos {
			vNames = append(vNames, v.Name())
		}
		if !AreSameMovieMultiVersion(vNames) {
			return nil, nil, nil
		}
	}

	// 查找 movie.nfo 或与首个视频同名的 .nfo（无 NFO 则跳过）
	nfoPath := filepath.Join(dirPath, "movie.nfo")
	found, err := metadataExists(nfoPath)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		base := strings.TrimSuffix(videos[0].Name(), filepath.Ext(videos[0].Name()))
		candidate := filepath.Join(dirPath, base+".nfo")
		found, err = metadataExists(candidate)
		if err != nil {
			return nil, nil, err
		}
		if found {
			nfoPath = candidate
		} else {
			return nil, nil, nil
		}
	}

	var meta tvshowNFO
	if err := readXMLFile(nfoPath, &meta); err != nil {
		return nil, nil, fmt.Errorf("无法解析 %s：%w", nfoPath, err)
	}

	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = filepath.Base(dirPath)
	}
	itemID := hashID(sourceID, dirPath)
	if IsGroupingDirName(filepath.Base(dirPath)) {
		itemID = hashID(sourceID, "movie", filepath.Join(dirPath, videos[0].Name()))
	}
	item := &model.MediaItem{
		ID:            itemID,
		SourceID:      sourceID,
		SourceType:    model.SourceLocal,
		MediaType:     model.MediaMovie,
		Title:          title,
		OriginalTitle:  strings.TrimSpace(meta.OriginalTitle),
		TMDBID:         parseInt(meta.TMDBID),
		BangumiID:      parseInt(meta.BangumiID),
		EpisodeGroupID: strings.TrimSpace(meta.TMDBEGID),
		Plot:           strings.TrimSpace(meta.Plot),
		Rating:        parseRating(meta),
		Year:          parseInt(meta.Year),
		Premiered:     firstNonEmpty(strings.TrimSpace(meta.Premiered), strings.TrimSpace(meta.ReleaseDate)),
		Runtime:       parsePositiveInt(meta.Runtime),
		Genres:        cleanSlice(meta.Genres),
		Collection:    strings.TrimSpace(meta.Set.Name),
		Actors:        parseActors(meta),
		DirPath:       dirPath,
		PosterPath:    findArtwork(dirPath, []string{"poster", "folder", "cover"}),
		BackdropPath:  findArtwork(dirPath, []string{"fanart", "backdrop", "background"}),
		LogoPath:      findArtwork(dirPath, []string{"clearlogo", "logo"}),
		UpdatedAt:     time.Now().UnixMilli(),
	}
	if item.Year == 0 && len(item.Premiered) >= 4 {
		item.Year = parseInt(item.Premiered[:4])
	}

	eps := make([]model.EpisodeItem, 0, len(videos))
	for idx, v := range videos {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		info, statErr := v.Info()
		if statErr != nil {
			return nil, nil, statErr
		}
		vPath := filepath.Join(dirPath, v.Name())
		ext := strings.ToLower(filepath.Ext(v.Name()))
		base := strings.TrimSuffix(v.Name(), filepath.Ext(v.Name()))
		eps = append(eps, model.EpisodeItem{
			ID:           hashID(itemID, vPath),
			ItemID:       itemID,
			Season:       1,
			SeasonTitle:  "正片",
			Episode:      float64(idx + 1),
			EpisodeTitle: title,
			Overview:     item.Plot,
			Aired:        item.Premiered,
			Runtime:      formatRuntime(item.Runtime),
			FilePath:     vPath,
			FileName:     v.Name(),
			ExtName:      strings.ToUpper(strings.TrimPrefix(ext, ".")),
			FileSize:     info.Size(),
			ThumbPath:    findThumb(dirPath, base),
			VersionLabel: detectVersionLabel(v.Name()),
			DanmakuPath:  findDanmakuXML(dirPath, base),
			Subtitles:    FindSidecarSubtitlesEnhanced(dirPath, base, 1, 1, false),
			LastModify:   info.ModTime().UnixMilli(),
		})
	}
	item.EpisodeCount = len(eps)
	item.TotalEpisodes = len(eps)
	return item, eps, nil
}

func buildEpisode(itemID, seriesDir, videoPath string, info fs.FileInfo, seasonTitles map[int]string) model.EpisodeItem {
	dir := filepath.Dir(videoPath)
	fileName := info.Name()
	ext := strings.ToLower(filepath.Ext(fileName))
	base := strings.TrimSuffix(fileName, filepath.Ext(fileName))

	season := -1
	episode := -1.0
	if m := reSxxExx.FindStringSubmatch(base); len(m) == 3 {
		season = parseInt(m[1])
		if v, err := strconv.ParseFloat(m[2], 64); err == nil {
			episode = v
		}
	} else {
		// 兼容字幕组常见命名（如 [Lilith-Raws] 番名 - 02 [1080p]、[02]、第02话 等）
		parsed := ParseMediaName(base)
		if parsed.Season >= 0 {
			season = parsed.Season
		}
		if parsed.Episode >= 0 {
			episode = parsed.Episode
		}
	}
	if season < 0 && dir != seriesDir {
		if s, ok := ParseSeasonDirName(filepath.Base(dir)); ok {
			season = s
		} else if m := reSeason.FindStringSubmatch(filepath.Base(dir)); len(m) == 2 {
			season = parseInt(m[1])
		}
	}
	if season < 0 {
		season = 1
	}
	if episode < 0 {
		episode = 1.0
	}

	epTitle := base
	overview := ""
	aired := ""
	runtimeStr := ""

	epNFOPath := filepath.Join(dir, base+".nfo")
	if fileExists(epNFOPath) {
		var em episodeNFO
		if readXMLFile(epNFOPath, &em) == nil {
			if t := strings.TrimSpace(em.Title); t != "" {
				epTitle = t
			}
			overview = strings.TrimSpace(em.Plot)
			aired = strings.TrimSpace(em.Aired)
			if sVal := strings.TrimSpace(em.Season); sVal != "" {
				if parsed, err := strconv.Atoi(sVal); err == nil {
					season = parsed
				}
			}
			if eVal := strings.TrimSpace(em.Episode); eVal != "" {
				if parsed, err := strconv.ParseFloat(eVal, 64); err == nil {
					episode = parsed
				}
			}
			if rt := parsePositiveInt(em.Runtime); rt > 0 {
				runtimeStr = formatRuntime(rt)
			}
		}
	}

	seasonTitle := seasonTitles[season]
	if seasonTitle == "" {
		if season == 0 {
			seasonTitle = "特别篇"
		} else {
			seasonTitle = "第 " + strconv.Itoa(season) + " 季"
		}
	}

	return model.EpisodeItem{
		ID:           hashID(itemID, videoPath),
		ItemID:       itemID,
		Season:       season,
		SeasonTitle:  seasonTitle,
		Episode:      episode,
		EpisodeTitle: epTitle,
		Overview:     overview,
		Aired:        aired,
		Runtime:      runtimeStr,
		FilePath:     videoPath,
		FileName:     fileName,
		ExtName:      strings.ToUpper(strings.TrimPrefix(ext, ".")),
		FileSize:     info.Size(),
		ThumbPath:    findThumb(dir, base),
		VersionLabel: detectVersionLabel(fileName),
		DanmakuPath:  findDanmakuXML(dir, base),
		Subtitles:    FindSidecarSubtitlesEnhanced(dir, base, season, episode, true),
		LastModify:   info.ModTime().UnixMilli(),
	}
}

// findSidecarSubtitles 查找与视频文件同前缀的外挂字幕文件。
func findSidecarSubtitles(dir, videoBase string) []model.SubtitleTrack {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []model.SubtitleTrack{}
	}
	tracks := make([]model.SubtitleTrack, 0)
	prefix := strings.ToLower(videoBase)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if !subExts[ext] {
			continue
		}
		nameNoExt := strings.TrimSuffix(name, filepath.Ext(name))
		lowerNoExt := strings.ToLower(nameNoExt)
		if lowerNoExt != prefix && !strings.HasPrefix(lowerNoExt, prefix+".") && !strings.HasPrefix(lowerNoExt, prefix+"_") {
			continue
		}
		suffix := strings.TrimLeft(nameNoExt[len(videoBase):], "._- ")
		lang := detectSubLang(suffix)
		title := suffix
		if title == "" {
			title = strings.ToUpper(strings.TrimPrefix(ext, ".")) + " 外挂字幕"
		}
		tracks = append(tracks, model.SubtitleTrack{
			Title:    title,
			Language: lang,
			Format:   strings.TrimPrefix(ext, "."),
			FilePath: filepath.Join(dir, name),
		})
	}
	return tracks
}

func detectSubLang(tag string) string {
	low := strings.ToLower(tag)
	switch {
	case strings.Contains(low, "chs") || strings.Contains(low, "sc") || strings.Contains(low, "zh-cn") || strings.Contains(low, "简体"):
		return "zh-Hans"
	case strings.Contains(low, "cht") || strings.Contains(low, "tc") || strings.Contains(low, "zh-tw") || strings.Contains(low, "繁体"):
		return "zh-Hant"
	case strings.Contains(low, "zh") || strings.Contains(low, "chi") || strings.Contains(low, "cn"):
		return "zh"
	case strings.Contains(low, "jpn") || strings.Contains(low, "ja") || strings.Contains(low, "jp"):
		return "ja"
	case strings.Contains(low, "eng") || strings.Contains(low, "en"):
		return "en"
	default:
		return "und"
	}
}

func findArtwork(dir string, names []string) string {
	for _, name := range names {
		for _, ext := range imageExts {
			p := filepath.Join(dir, name+ext)
			if fileExists(p) {
				return p
			}
		}
	}
	return ""
}

func findThumb(dir, videoBase string) string {
	candidates := []string{videoBase + "-thumb", videoBase}
	for _, c := range candidates {
		for _, ext := range imageExts {
			p := filepath.Join(dir, c+ext)
			if fileExists(p) {
				return p
			}
		}
	}
	return ""
}

func readXMLFile(path string, target any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return xml.Unmarshal(raw, target)
}

func parseRating(meta tvshowNFO) float64 {
	if v, err := strconv.ParseFloat(strings.TrimSpace(meta.Rating), 64); err == nil && v > 0 {
		return v
	}
	for _, r := range meta.Ratings {
		if v, err := strconv.ParseFloat(strings.TrimSpace(r.Value), 64); err == nil && v > 0 {
			return v
		}
	}
	return 0
}

func parseInt(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}

func parsePositiveInt(s string) int {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(strings.ToLower(s), "min")
	s = strings.TrimSpace(s)
	v, _ := strconv.Atoi(s)
	if v < 0 {
		return 0
	}
	return v
}

func formatRuntime(minutes int) string {
	if minutes <= 0 {
		return ""
	}
	return strconv.Itoa(minutes) + " 分钟"
}

func cleanSlice(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// ResolveSTRMTarget 读取 .strm 文件首条有效播放地址（兼容 UTF-8 BOM、# 注释行、HTTP(S) 直链、file:// 与相对/绝对本地路径）。
func ResolveSTRMTarget(strmPath string) (string, error) {
	f, err := os.Open(strmPath)
	if err != nil {
		return "", fmt.Errorf("无法打开 .strm 文件：%w", err)
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return "", fmt.Errorf("读取 .strm 文件失败：%w", err)
	}
	text := strings.TrimPrefix(string(raw), "\xef\xbb\xbf")
	var target string
	for _, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		target = s
		break
	}
	if target == "" {
		return "", fmt.Errorf(".strm 文件内容为空：%s", filepath.Base(strmPath))
	}

	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "file://") {
		if u, parseErr := url.Parse(target); parseErr == nil {
			p := filepath.FromSlash(u.Path)
			if runtime.GOOS == "windows" {
				p = strings.TrimPrefix(p, `\`)
			}
			return p, nil
		}
	}
	if strings.Contains(target, "://") {
		return target, nil
	}
	if !filepath.IsAbs(target) {
		return filepath.Clean(filepath.Join(filepath.Dir(strmPath), target)), nil
	}
	return filepath.Clean(target), nil
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func hashID(parts ...string) string {
	h := sha1.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func parseActors(meta tvshowNFO) []model.Actor {
	if len(meta.Actors) == 0 {
		return []model.Actor{}
	}
	out := make([]model.Actor, 0, len(meta.Actors))
	seen := map[string]bool{}
	for _, a := range meta.Actors {
		name := strings.TrimSpace(a.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, model.Actor{
			Name:  name,
			Role:  strings.TrimSpace(a.Role),
			Thumb: strings.TrimSpace(a.Thumb),
			Type:  strings.TrimSpace(a.Type),
		})
		if len(out) >= 24 {
			break
		}
	}
	return out
}

// findDanmakuXML 查找与视频同名的本地 XML 弹幕文件。
func findDanmakuXML(dir, videoBase string) string {
	p := filepath.Join(dir, videoBase+".xml")
	if fileExists(p) {
		return p
	}
	return ""
}

// detectVersionLabel 从视频文件名中提取分辨率、HDR/杜比视界与编码版本标签。
func detectVersionLabel(fileName string) string {
	low := strings.ToLower(fileName)
	tags := make([]string, 0, 4)
	switch {
	case strings.Contains(low, "2160p") || strings.Contains(low, "4k"):
		tags = append(tags, "4K")
	case strings.Contains(low, "1080p"):
		tags = append(tags, "1080P")
	case strings.Contains(low, "720p"):
		tags = append(tags, "720P")
	}
	if strings.Contains(low, "dovi") || strings.Contains(low, "dolby") || strings.Contains(low, ".dv.") || strings.Contains(low, "[dv]") {
		tags = append(tags, "杜比视界")
	} else if strings.Contains(low, "hdr10+") {
		tags = append(tags, "HDR10+")
	} else if strings.Contains(low, "hdr") {
		tags = append(tags, "HDR")
	}
	switch {
	case strings.Contains(low, "av1"):
		tags = append(tags, "AV1")
	case strings.Contains(low, "hevc") || strings.Contains(low, "x265") || strings.Contains(low, "h265"):
		tags = append(tags, "HEVC")
	case strings.Contains(low, "10bit") || strings.Contains(low, "ma10p"):
		tags = append(tags, "10bit")
	}
	if len(tags) == 0 {
		return strings.ToUpper(strings.TrimPrefix(filepath.Ext(fileName), "."))
	}
	return strings.Join(tags, " · ")
}

// EpisodeID 使用与扫描器相同的作品标识和视频路径生成单集标识。
func EpisodeID(itemID, path string) string { return hashID(itemID, path) }
