package local

import (
	"context"
	"encoding/xml"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
)

// ScanFSWithOptions 通过统一的 mediafs.FS 接口递归扫描远程文件系统（WebDAV / SMB / NFS），
// 复用本地扫描器的全部命名识别、多季、平铺多电影、NFO 解析、多背景图与外挂字幕匹配规则，
// 并针对网络文件系统做单次 ReadDir 内存匹配以最大限度减少网络往返。
func ScanFSWithOptions(
	ctx context.Context,
	fsys mediafs.FS,
	sourceID, sourceType string,
	rootDirs []string,
	opts ScanOptions,
	onProgress func(scanned, items, episodes int, msg string),
) (*ScanResult, error) {
	if fsys == nil {
		return nil, fmt.Errorf("未提供文件系统实例")
	}
	res := &ScanResult{
		Items:       make([]model.MediaItem, 0),
		Episodes:    make(map[string][]model.EpisodeItem),
		ScrapeHints: make(map[string]ScrapeHint),
	}
	totalEps := 0
	validRoots := make([]string, 0, len(rootDirs))
	var inaccessible []string

	for _, r := range rootDirs {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		cleanRoot := fsys.Clean(r)
		if _, err := fsys.ReadDir(ctx, cleanRoot); err != nil {
			inaccessible = append(inaccessible, fmt.Sprintf("%s（%v）", r, err))
			continue
		}
		validRoots = append(validRoots, cleanRoot)
	}
	if len(inaccessible) > 0 {
		return nil, fmt.Errorf("以下远程目录无法访问，已中止扫描以保护现有媒体库索引：%s", strings.Join(inaccessible, "；"))
	}
	if len(validRoots) == 0 {
		return nil, fmt.Errorf("未配置有效的远程媒体目录")
	}

	var walkDir func(dirPath string, depth int) error
	walkDir = func(dirPath string, depth int) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if depth > 12 {
			return nil
		}
		entries, err := fsys.ReadDir(ctx, dirPath)
		if err != nil {
			return err
		}
		res.Scanned++

		byLower := make(map[string]mediafs.Entry, len(entries))
		var subDirs []mediafs.Entry
		var seasonSubDirs []mediafs.Entry
		var directVideos []mediafs.Entry

		for _, e := range entries {
			if shouldSkipRemoteDirName(e.Name) {
				continue
			}
			byLower[strings.ToLower(e.Name)] = e
			if e.IsDir {
				subDirs = append(subDirs, e)
				if _, ok := ParseSeasonDirName(e.Name); ok {
					seasonSubDirs = append(seasonSubDirs, e)
				}
				continue
			}
			if videoExts[strings.ToLower(path.Ext(e.Name))] {
				directVideos = append(directVideos, e)
			}
		}

		// 1. 已含 tvshow.nfo → 剧集目录
		if tvEntry, ok := byLower["tvshow.nfo"]; ok && !tvEntry.IsDir {
			item, eps, parseErr := parseRemoteSeriesDir(ctx, fsys, sourceID, sourceType, dirPath, tvEntry.Path, entries)
			if parseErr == nil && item != nil && len(eps) > 0 {
				item.ScrapeStatus = "nfo"
				item.Fingerprint = computeItemFingerprint(eps)
				res.Items = append(res.Items, *item)
				res.Episodes[item.ID] = eps
				res.ScrapeHints[item.ID] = ScrapeHint{CleanTitle: item.Title, HintYear: item.Year, HintTMDBID: item.TMDBID, HasNFO: true}
				totalEps += len(eps)
				if opts.OnItemDiscovered != nil {
					opts.OnItemDiscovered(*item, eps)
				}
				if onProgress != nil {
					onProgress(res.Scanned, len(res.Items), totalEps, "已扫描："+item.Title)
				}
				return nil
			}
		}

		// 2. 含 movie.nfo 或同名单电影 .nfo（非平铺多部不同电影）→ 电影目录
		if len(directVideos) > 0 && len(seasonSubDirs) == 0 {
			isMultiDiffMovies := false
			if len(directVideos) > 1 {
				vNames := make([]string, 0, len(directVideos))
				for _, v := range directVideos {
					vNames = append(vNames, v.Name)
				}
				isMultiDiffMovies = !AreSameMovieMultiVersion(vNames)
			}
			if !isMultiDiffMovies {
				var nfoEntry *mediafs.Entry
				if e, ok := byLower["movie.nfo"]; ok && !e.IsDir {
					ec := e
					nfoEntry = &ec
				} else {
					base := strings.TrimSuffix(directVideos[0].Name, path.Ext(directVideos[0].Name))
					if e, ok := byLower[strings.ToLower(base+".nfo")]; ok && !e.IsDir {
						ec := e
						nfoEntry = &ec
					}
				}
				if nfoEntry != nil {
					item, eps, parseErr := parseRemoteMovieDir(ctx, fsys, sourceID, sourceType, dirPath, nfoEntry.Path, directVideos, entries)
					if parseErr == nil && item != nil && len(eps) > 0 {
						item.ScrapeStatus = "nfo"
						item.Fingerprint = computeItemFingerprint(eps)
						res.Items = append(res.Items, *item)
						res.Episodes[item.ID] = eps
						res.ScrapeHints[item.ID] = ScrapeHint{CleanTitle: item.Title, HintYear: item.Year, HintTMDBID: item.TMDBID, HasNFO: true}
						totalEps += len(eps)
						if opts.OnItemDiscovered != nil {
							opts.OnItemDiscovered(*item, eps)
						}
						if onProgress != nil {
							onProgress(res.Scanned, len(res.Items), totalEps, "已扫描："+item.Title)
						}
						return nil
					}
				}
			}
		}

		// 3. 无 NFO 模式：透明穿透纯分组目录，自动识别剧集 / 电影 / 平铺多电影
		if opts.IncludeUnscraped && (len(seasonSubDirs) > 0 || len(directVideos) > 0) {
			uItems, uEps, uHints, skipChildren, uErr := parseRemoteUnscrapedDir(ctx, fsys, sourceID, sourceType, dirPath, entries, seasonSubDirs, directVideos)
			if uErr == nil && len(uItems) > 0 {
				for _, it := range uItems {
					eps := uEps[it.ID]
					if len(eps) == 0 {
						continue
					}
					res.Items = append(res.Items, it)
					res.Episodes[it.ID] = eps
					if h, ok := uHints[it.ID]; ok {
						res.ScrapeHints[it.ID] = h
					}
					totalEps += len(eps)
					if opts.OnItemDiscovered != nil {
						opts.OnItemDiscovered(it, eps)
					}
					if onProgress != nil {
						onProgress(res.Scanned, len(res.Items), totalEps, "已识别："+it.Title)
					}
				}
				if skipChildren {
					return nil
				}
			}
		}

		// 4. 递归扫描子目录
		for _, sub := range subDirs {
			if err := walkDir(sub.Path, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	for _, root := range validRoots {
		if err := walkDir(root, 0); err != nil {
			return nil, err
		}
	}

	sort.Slice(res.Items, func(i, j int) bool {
		if res.Items[i].UpdatedAt != res.Items[j].UpdatedAt {
			return res.Items[i].UpdatedAt > res.Items[j].UpdatedAt
		}
		return res.Items[i].Title < res.Items[j].Title
	})
	return res, nil
}

func shouldSkipRemoteDirName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") {
		return true
	}
	switch strings.ToLower(name) {
	case "@eadir", "#recycle", "$recycle.bin", "system volume information", "subs", "subtitles", "字幕":
		return true
	}
	return false
}

func readRemoteXML(ctx context.Context, fsys mediafs.FS, p string, out any) error {
	raw, err := fsys.ReadFile(ctx, p)
	if err != nil {
		return err
	}
	cleaned := strings.TrimPrefix(string(raw), "\xef\xbb\xbf")
	return xml.Unmarshal([]byte(cleaned), out)
}

func findRemoteArtwork(entries []mediafs.Entry, stems []string) string {
	byLower := make(map[string]string, len(entries))
	for _, e := range entries {
		if !e.IsDir {
			byLower[strings.ToLower(e.Name)] = e.Path
		}
	}
	for _, stem := range stems {
		lowStem := strings.ToLower(stem)
		for _, ext := range imageExts {
			if p, ok := byLower[lowStem+ext]; ok {
				return p
			}
		}
	}
	return ""
}

func findRemoteBackdrops(entries []mediafs.Entry, prefix string) []string {
	byLower := make(map[string]string, len(entries))
	for _, e := range entries {
		if !e.IsDir {
			byLower[strings.ToLower(e.Name)] = e.Path
		}
	}
	makeStem := func(s string) string {
		if prefix == "" {
			return s
		}
		return strings.ToLower(prefix) + "-" + s
	}
	out := make([]string, 0, 4)
	seen := make(map[string]bool)
	tryAdd := func(stem string) {
		for _, ext := range imageExts {
			if p, ok := byLower[stem+ext]; ok && !seen[p] {
				seen[p] = true
				out = append(out, p)
				return
			}
		}
	}
	tryAdd(makeStem("fanart"))
	for i := 1; i <= 9; i++ {
		tryAdd(makeStem(fmt.Sprintf("fanart%d", i)))
	}
	if len(out) == 0 {
		tryAdd(makeStem("backdrop"))
		tryAdd(makeStem("background"))
	}
	return out
}

func findRemoteSidecarSubs(entries []mediafs.Entry, videoBase string, season int, episode float64) []model.SubtitleTrack {
	tracks := make([]model.SubtitleTrack, 0)
	lowBase := strings.ToLower(videoBase)
	var unmatched []mediafs.Entry
	for _, e := range entries {
		if e.IsDir {
			continue
		}
		ext := strings.ToLower(path.Ext(e.Name))
		if !model.IsSubtitleExtension(ext) {
			continue
		}
		stem := strings.TrimSuffix(e.Name, path.Ext(e.Name))
		lowStem := strings.ToLower(stem)
		if lowStem == lowBase || strings.HasPrefix(lowStem, lowBase+".") || strings.HasPrefix(lowStem, lowBase+"_") || strings.HasPrefix(lowStem, lowBase+"-") {
			tag := strings.TrimLeft(stem[len(videoBase):], "._- ")
			title := tag
			if title == "" {
				title = strings.TrimPrefix(strings.ToUpper(ext), ".")
			}
			tracks = append(tracks, model.SubtitleTrack{
				Title:    title,
				Language: detectSubLang(tag),
				Format:   strings.TrimPrefix(strings.ToUpper(ext), "."),
				FilePath: e.Path,
			})
		} else {
			unmatched = append(unmatched, e)
		}
	}
	if episode > 0 && len(unmatched) > 0 {
		for _, e := range unmatched {
			stem := strings.TrimSuffix(e.Name, path.Ext(e.Name))
			parsed := ParseMediaName(stem)
			if !parsed.HasSeasonEp || parsed.Episode != episode {
				continue
			}
			if parsed.Season >= 0 && parsed.Season != season {
				continue
			}
			ext := strings.ToLower(path.Ext(e.Name))
			tracks = append(tracks, model.SubtitleTrack{
				Title:    stem,
				Language: detectSubLang(stem),
				Format:   strings.TrimPrefix(strings.ToUpper(ext), "."),
				FilePath: e.Path,
			})
		}
	}
	return tracks
}

func findRemoteDanmaku(entries []mediafs.Entry, videoBase string) string {
	target := strings.ToLower(videoBase + ".xml")
	for _, e := range entries {
		if !e.IsDir && strings.ToLower(e.Name) == target {
			return e.Path
		}
	}
	return ""
}

func parseRemoteSeriesDir(
	ctx context.Context,
	fsys mediafs.FS,
	sourceID, sourceType, dirPath, nfoPath string,
	rootEntries []mediafs.Entry,
) (*model.MediaItem, []model.EpisodeItem, error) {
	var meta tvshowNFO
	if err := readRemoteXML(ctx, fsys, nfoPath, &meta); err != nil {
		return nil, nil, err
	}
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = fsys.Base(dirPath)
	}
	itemID := hashID(sourceID, dirPath)
	bds := findRemoteBackdrops(rootEntries, "")
	backdrop := ""
	if len(bds) > 0 {
		backdrop = bds[0]
	}
	item := &model.MediaItem{
		ID:             itemID,
		SourceID:       sourceID,
		SourceType:     sourceType,
		MediaType:      model.MediaSeries,
		Title:          title,
		OriginalTitle:  strings.TrimSpace(meta.OriginalTitle),
		TMDBID:         parseInt(meta.TMDBID),
		EpisodeGroupID: strings.TrimSpace(meta.TMDBEGID),
		Plot:           strings.TrimSpace(meta.Plot),
		Tagline:        strings.TrimSpace(meta.Tagline),
		Director:       strings.Join(cleanSlice(meta.Directors), "、"),
		Rating:         parseRating(meta),
		Year:           parseInt(meta.Year),
		Premiered:      firstNonEmpty(strings.TrimSpace(meta.Premiered), strings.TrimSpace(meta.ReleaseDate)),
		Runtime:        parsePositiveInt(meta.Runtime),
		Genres:         cleanSlice(meta.Genres),
		Collection:     strings.TrimSpace(meta.Set.Name),
		Actors:         parseActors(meta),
		DirPath:        dirPath,
		PosterPath:     findRemoteArtwork(rootEntries, []string{"poster", "folder", "cover"}),
		BackdropPath:   backdrop,
		BackdropPaths:  bds,
		LogoPath:       findRemoteArtwork(rootEntries, []string{"clearlogo", "logo"}),
		UpdatedAt:      time.Now().UnixMilli(),
	}
	if item.Year == 0 && len(item.Premiered) >= 4 {
		item.Year = parseInt(item.Premiered[:4])
	}

	seasonTitles := map[int]string{}
	eps := make([]model.EpisodeItem, 0)

	var collect func(curDir string, entries []mediafs.Entry, parentSeason int, depth int) error
	collect = func(curDir string, entries []mediafs.Entry, parentSeason int, depth int) error {
		if depth > 4 {
			return nil
		}
		// 检查季目录 season.nfo
		for _, e := range entries {
			if !e.IsDir && strings.EqualFold(e.Name, "season.nfo") {
				var sm seasonNFO
				if readRemoteXML(ctx, fsys, e.Path, &sm) == nil && strings.TrimSpace(sm.Title) != "" {
					if rawNum := strings.TrimSpace(sm.SeasonNumber); rawNum != "" {
						if sn, err := strconv.Atoi(rawNum); err == nil && sn >= 0 {
							seasonTitles[sn] = strings.TrimSpace(sm.Title)
						}
					} else if parentSeason >= 0 {
						seasonTitles[parentSeason] = strings.TrimSpace(sm.Title)
					}
				}
			}
		}

		for _, e := range entries {
			if e.IsDir {
				if shouldSkipRemoteDirName(e.Name) {
					continue
				}
				subSeason := parentSeason
				if sn, ok := ParseSeasonDirName(e.Name); ok {
					subSeason = sn
				}
				subEntries, err := fsys.ReadDir(ctx, e.Path)
				if err != nil {
					continue
				}
				_ = collect(e.Path, subEntries, subSeason, depth+1)
				continue
			}
			ext := strings.ToLower(path.Ext(e.Name))
			if !videoExts[ext] {
				continue
			}
			ep := buildRemoteEpisode(ctx, fsys, itemID, e, entries, parentSeason, seasonTitles)
			eps = append(eps, ep)
		}
		return nil
	}

	_ = collect(dirPath, rootEntries, -1, 0)
	sortEpisodes(eps)
	item.EpisodeCount = len(eps)
	item.TotalEpisodes = len(eps)
	return item, eps, nil
}

func buildRemoteEpisode(
	ctx context.Context,
	fsys mediafs.FS,
	itemID string,
	v mediafs.Entry,
	siblingEntries []mediafs.Entry,
	dirSeason int,
	seasonTitles map[int]string,
) model.EpisodeItem {
	ext := path.Ext(v.Name)
	base := strings.TrimSuffix(v.Name, ext)
	parsed := ParseMediaName(base)

	season := parsed.Season
	if season < 0 && dirSeason >= 0 {
		season = dirSeason
	}
	if season < 0 {
		season = 1
	}
	episode := parsed.Episode
	if episode < 0 {
		episode = 1
	}

	epTitle := base
	overview := ""
	aired := ""
	runtimeStr := ""

	// 若同目录存在同名 <base>.nfo，读取单集元数据
	targetNFO := strings.ToLower(base + ".nfo")
	for _, se := range siblingEntries {
		if !se.IsDir && strings.ToLower(se.Name) == targetNFO {
			var em episodeNFO
			if readRemoteXML(ctx, fsys, se.Path, &em) == nil {
				if t := strings.TrimSpace(em.Title); t != "" {
					epTitle = t
				}
				overview = strings.TrimSpace(em.Plot)
				aired = strings.TrimSpace(em.Aired)
				if sVal := strings.TrimSpace(em.Season); sVal != "" {
					if sv, err := strconv.Atoi(sVal); err == nil {
						season = sv
					}
				}
				if eVal := strings.TrimSpace(em.Episode); eVal != "" {
					if ev, err := strconv.ParseFloat(eVal, 64); err == nil {
						episode = ev
					}
				}
				if rt := parsePositiveInt(em.Runtime); rt > 0 {
					runtimeStr = formatRuntime(rt)
				}
			}
			break
		}
	}

	seasonTitle := seasonTitles[season]
	if seasonTitle == "" {
		if season == 0 {
			seasonTitle = "特别篇"
		} else {
			seasonTitle = fmt.Sprintf("第 %d 季", season)
		}
	}

	thumb := findRemoteArtwork(siblingEntries, []string{base + "-thumb", base})
	return model.EpisodeItem{
		ID:           hashID(itemID, v.Path),
		ItemID:       itemID,
		Season:       season,
		SeasonTitle:  seasonTitle,
		Episode:      episode,
		EpisodeEnd:   parsed.EpisodeEnd,
		EpisodeTitle: epTitle,
		Overview:     overview,
		Aired:        aired,
		Runtime:      runtimeStr,
		FilePath:     v.Path,
		FileName:     v.Name,
		ExtName:      strings.ToUpper(strings.TrimPrefix(ext, ".")),
		FileSize:     v.Size,
		ThumbPath:    thumb,
		VersionLabel: detectVersionLabel(v.Name),
		DanmakuPath:  findRemoteDanmaku(siblingEntries, base),
		Subtitles:    findRemoteSidecarSubs(siblingEntries, base, season, episode),
		LastModify:   v.ModTime.UnixMilli(),
	}
}

func parseRemoteMovieDir(
	ctx context.Context,
	fsys mediafs.FS,
	sourceID, sourceType, dirPath, nfoPath string,
	videos, entries []mediafs.Entry,
) (*model.MediaItem, []model.EpisodeItem, error) {
	var meta tvshowNFO
	if err := readRemoteXML(ctx, fsys, nfoPath, &meta); err != nil {
		return nil, nil, err
	}
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = fsys.Base(dirPath)
	}
	itemID := hashID(sourceID, dirPath)
	if IsGroupingDirName(fsys.Base(dirPath)) {
		itemID = hashID(sourceID, "movie", videos[0].Path)
	}
	bds := findRemoteBackdrops(entries, "")
	backdrop := ""
	if len(bds) > 0 {
		backdrop = bds[0]
	}
	item := &model.MediaItem{
		ID:            itemID,
		SourceID:      sourceID,
		SourceType:    sourceType,
		MediaType:     model.MediaMovie,
		Title:         title,
		OriginalTitle: strings.TrimSpace(meta.OriginalTitle),
		TMDBID:        parseInt(meta.TMDBID),
		Plot:          strings.TrimSpace(meta.Plot),
		Rating:        parseRating(meta),
		Year:          parseInt(meta.Year),
		Premiered:     firstNonEmpty(strings.TrimSpace(meta.Premiered), strings.TrimSpace(meta.ReleaseDate)),
		Runtime:       parsePositiveInt(meta.Runtime),
		Genres:        cleanSlice(meta.Genres),
		Collection:    strings.TrimSpace(meta.Set.Name),
		Actors:        parseActors(meta),
		DirPath:       dirPath,
		PosterPath:    findRemoteArtwork(entries, []string{"poster", "folder", "cover"}),
		BackdropPath:  backdrop,
		BackdropPaths: bds,
		LogoPath:      findRemoteArtwork(entries, []string{"clearlogo", "logo"}),
		UpdatedAt:     time.Now().UnixMilli(),
	}
	if item.Year == 0 && len(item.Premiered) >= 4 {
		item.Year = parseInt(item.Premiered[:4])
	}

	eps := make([]model.EpisodeItem, 0, len(videos))
	for idx, v := range videos {
		ext := path.Ext(v.Name)
		base := strings.TrimSuffix(v.Name, ext)
		epTitle := title
		if len(videos) > 1 {
			epTitle = fmt.Sprintf("%s（版本 %d）", title, idx+1)
		}
		eps = append(eps, model.EpisodeItem{
			ID:           hashID(itemID, v.Path),
			ItemID:       itemID,
			Season:       1,
			SeasonTitle:  "正片",
			Episode:      1,
			EpisodeTitle: epTitle,
			FilePath:     v.Path,
			FileName:     v.Name,
			ExtName:      strings.ToUpper(strings.TrimPrefix(ext, ".")),
			FileSize:     v.Size,
			ThumbPath:    backdrop,
			VersionLabel: detectVersionLabel(v.Name),
			DanmakuPath:  findRemoteDanmaku(entries, base),
			Subtitles:    findRemoteSidecarSubs(entries, base, 1, 1),
			LastModify:   v.ModTime.UnixMilli(),
		})
	}
	item.EpisodeCount = len(eps)
	item.TotalEpisodes = len(eps)
	return item, eps, nil
}

func parseRemoteUnscrapedDir(
	ctx context.Context,
	fsys mediafs.FS,
	sourceID, sourceType, dirPath string,
	entries, seasonSubDirs, directVideos []mediafs.Entry,
) ([]model.MediaItem, map[string][]model.EpisodeItem, map[string]ScrapeHint, bool, error) {
	epMap := make(map[string][]model.EpisodeItem)
	hints := make(map[string]ScrapeHint)
	dirName := fsys.Base(dirPath)
	dirParsed := ParseMediaName(dirName)

	// 情况 A：包含季子目录 → 剧集
	if len(seasonSubDirs) > 0 {
		itemID := hashID(sourceID, dirPath)
		eps := make([]model.EpisodeItem, 0)
		seasonTitles := map[int]string{}
		var latestMod int64

		for _, sDir := range seasonSubDirs {
			sNum, _ := ParseSeasonDirName(sDir.Name)
			sEntries, err := fsys.ReadDir(ctx, sDir.Path)
			if err != nil {
				continue
			}
			for _, se := range sEntries {
				if !se.IsDir && strings.EqualFold(se.Name, "season.nfo") {
					var sm seasonNFO
					if readRemoteXML(ctx, fsys, se.Path, &sm) == nil && strings.TrimSpace(sm.Title) != "" {
						seasonTitles[sNum] = strings.TrimSpace(sm.Title)
					}
				}
			}
			for _, se := range sEntries {
				if se.IsDir || !videoExts[strings.ToLower(path.Ext(se.Name))] {
					continue
				}
				ep := buildRemoteEpisode(ctx, fsys, itemID, se, sEntries, sNum, seasonTitles)
				eps = append(eps, ep)
				if se.ModTime.UnixMilli() > latestMod {
					latestMod = se.ModTime.UnixMilli()
				}
			}
		}
		for _, v := range directVideos {
			ep := buildRemoteEpisode(ctx, fsys, itemID, v, entries, 1, seasonTitles)
			eps = append(eps, ep)
			if v.ModTime.UnixMilli() > latestMod {
				latestMod = v.ModTime.UnixMilli()
			}
		}
		if len(eps) == 0 {
			return nil, nil, nil, true, nil
		}
		sortEpisodes(eps)
		if latestMod == 0 {
			latestMod = time.Now().UnixMilli()
		}
		bds := findRemoteBackdrops(entries, "")
		backdrop := ""
		if len(bds) > 0 {
			backdrop = bds[0]
		}
		item := model.MediaItem{
			ID:            itemID,
			SourceID:      sourceID,
			SourceType:    sourceType,
			MediaType:     model.MediaSeries,
			Title:         dirParsed.CleanTitle,
			Year:          dirParsed.Year,
			TMDBID:        dirParsed.TMDBID,
			DirPath:       dirPath,
			PosterPath:    findRemoteArtwork(entries, []string{"poster", "folder", "cover"}),
			BackdropPath:  backdrop,
			BackdropPaths: bds,
			LogoPath:      findRemoteArtwork(entries, []string{"clearlogo", "logo"}),
			TotalEpisodes: len(eps),
			EpisodeCount:  len(eps),
			UpdatedAt:     latestMod,
			Fingerprint:   computeItemFingerprint(eps),
		}
		epMap[itemID] = eps
		hints[itemID] = ScrapeHint{CleanTitle: dirParsed.CleanTitle, HintYear: dirParsed.Year, HintTMDBID: dirParsed.TMDBID, HintIMDbID: dirParsed.IMDbID}
		return []model.MediaItem{item}, epMap, hints, true, nil
	}

	// 判断直接视频属于剧集还是电影
	videoNames := make([]string, 0, len(directVideos))
	seasonEpHits := 0
	for _, v := range directVideos {
		videoNames = append(videoNames, v.Name)
		stem := strings.TrimSuffix(v.Name, path.Ext(v.Name))
		if ParseMediaName(stem).HasSeasonEp {
			seasonEpHits++
		}
	}

	// 情况 B：剧集
	if (len(directVideos) >= 2 && seasonEpHits >= 2) ||
		(len(directVideos) == 1 && ParseMediaName(strings.TrimSuffix(videoNames[0], path.Ext(videoNames[0]))).HasSeasonEp) {
		itemID := hashID(sourceID, dirPath)
		eps := make([]model.EpisodeItem, 0, len(directVideos))
		var latestMod int64
		for _, v := range directVideos {
			ep := buildRemoteEpisode(ctx, fsys, itemID, v, entries, 1, map[int]string{})
			eps = append(eps, ep)
			if v.ModTime.UnixMilli() > latestMod {
				latestMod = v.ModTime.UnixMilli()
			}
		}
		sortEpisodes(eps)
		titleHint := dirParsed
		if IsGroupingDirName(dirName) || dirName == "/" {
			firstStem := strings.TrimSuffix(videoNames[0], path.Ext(videoNames[0]))
			titleHint = ParseMediaName(firstStem)
		}
		if latestMod == 0 {
			latestMod = time.Now().UnixMilli()
		}
		bds := findRemoteBackdrops(entries, "")
		backdrop := ""
		if len(bds) > 0 {
			backdrop = bds[0]
		}
		item := model.MediaItem{
			ID:            itemID,
			SourceID:      sourceID,
			SourceType:    sourceType,
			MediaType:     model.MediaSeries,
			Title:         titleHint.CleanTitle,
			Year:          titleHint.Year,
			TMDBID:        titleHint.TMDBID,
			DirPath:       dirPath,
			PosterPath:    findRemoteArtwork(entries, []string{"poster", "folder", "cover"}),
			BackdropPath:  backdrop,
			BackdropPaths: bds,
			LogoPath:      findRemoteArtwork(entries, []string{"clearlogo", "logo"}),
			TotalEpisodes: len(eps),
			EpisodeCount:  len(eps),
			UpdatedAt:     latestMod,
			Fingerprint:   computeItemFingerprint(eps),
		}
		epMap[itemID] = eps
		hints[itemID] = ScrapeHint{CleanTitle: titleHint.CleanTitle, HintYear: titleHint.Year, HintTMDBID: titleHint.TMDBID, HintIMDbID: titleHint.IMDbID}
		return []model.MediaItem{item}, epMap, hints, true, nil
	}

	// 情况 C：单部电影或同片多版本
	if len(directVideos) == 1 || AreSameMovieMultiVersion(videoNames) {
		firstStem := strings.TrimSuffix(directVideos[0].Name, path.Ext(directVideos[0].Name))
		titleHint := dirParsed
		if IsGroupingDirName(dirName) || dirName == "/" || len(dirParsed.CleanTitle) <= 1 {
			titleHint = ParseMediaName(firstStem)
		} else {
			fp := ParseMediaName(firstStem)
			if titleHint.Year == 0 {
				titleHint.Year = fp.Year
			}
			if titleHint.TMDBID == 0 {
				titleHint.TMDBID = fp.TMDBID
			}
		}
		itemID := hashID(sourceID, dirPath)
		if IsGroupingDirName(dirName) || dirName == "/" {
			itemID = hashID(sourceID, "movie", directVideos[0].Path)
		}
		bds := findRemoteBackdrops(entries, "")
		backdrop := ""
		if len(bds) > 0 {
			backdrop = bds[0]
		}
		eps := make([]model.EpisodeItem, 0, len(directVideos))
		var latestMod int64
		for _, v := range directVideos {
			ext := path.Ext(v.Name)
			base := strings.TrimSuffix(v.Name, ext)
			eps = append(eps, model.EpisodeItem{
				ID:           hashID(itemID, v.Path),
				ItemID:       itemID,
				Season:       1,
				SeasonTitle:  "正片",
				Episode:      1,
				EpisodeTitle: titleHint.CleanTitle,
				FilePath:     v.Path,
				FileName:     v.Name,
				ExtName:      strings.ToUpper(strings.TrimPrefix(ext, ".")),
				FileSize:     v.Size,
				ThumbPath:    backdrop,
				VersionLabel: detectVersionLabel(v.Name),
				DanmakuPath:  findRemoteDanmaku(entries, base),
				Subtitles:    findRemoteSidecarSubs(entries, base, 1, 1),
				LastModify:   v.ModTime.UnixMilli(),
			})
			if v.ModTime.UnixMilli() > latestMod {
				latestMod = v.ModTime.UnixMilli()
			}
		}
		if latestMod == 0 {
			latestMod = time.Now().UnixMilli()
		}
		item := model.MediaItem{
			ID:            itemID,
			SourceID:      sourceID,
			SourceType:    sourceType,
			MediaType:     model.MediaMovie,
			Title:         titleHint.CleanTitle,
			Year:          titleHint.Year,
			TMDBID:        titleHint.TMDBID,
			DirPath:       dirPath,
			PosterPath:    findRemoteArtwork(entries, []string{"poster", "folder", "cover"}),
			BackdropPath:  backdrop,
			BackdropPaths: bds,
			LogoPath:      findRemoteArtwork(entries, []string{"clearlogo", "logo"}),
			TotalEpisodes: len(eps),
			EpisodeCount:  len(eps),
			UpdatedAt:     latestMod,
			Fingerprint:   computeItemFingerprint(eps),
		}
		epMap[itemID] = eps
		hints[itemID] = ScrapeHint{CleanTitle: titleHint.CleanTitle, HintYear: titleHint.Year, HintTMDBID: titleHint.TMDBID, HintIMDbID: titleHint.IMDbID}
		return []model.MediaItem{item}, epMap, hints, true, nil
	}

	// 情况 D：同一目录平铺多部不同电影（逐文件独立拆分，支持同前缀 .nfo 与前缀图像）
	outItems := make([]model.MediaItem, 0, len(directVideos))
	for _, v := range directVideos {
		ext := path.Ext(v.Name)
		base := strings.TrimSuffix(v.Name, ext)
		parsed := ParseMediaName(base)
		itemID := hashID(sourceID, "movie", v.Path)
		bds := findRemoteBackdrops(entries, base)
		backdrop := ""
		if len(bds) > 0 {
			backdrop = bds[0]
		}
		item := model.MediaItem{
			ID:            itemID,
			SourceID:      sourceID,
			SourceType:    sourceType,
			MediaType:     model.MediaMovie,
			Title:         parsed.CleanTitle,
			Year:          parsed.Year,
			TMDBID:        parsed.TMDBID,
			DirPath:       dirPath,
			PosterPath:    findRemoteArtwork(entries, []string{base + "-poster", base}),
			BackdropPath:  backdrop,
			BackdropPaths: bds,
			LogoPath:      findRemoteArtwork(entries, []string{base + "-clearlogo", base + "-logo"}),
			TotalEpisodes: 1,
			EpisodeCount:  1,
			UpdatedAt:     v.ModTime.UnixMilli(),
		}
		if item.UpdatedAt == 0 {
			item.UpdatedAt = time.Now().UnixMilli()
		}
		// 若存在同名 <base>.nfo，直接回读
		targetNFO := strings.ToLower(base + ".nfo")
		hasNFO := false
		for _, e := range entries {
			if !e.IsDir && strings.ToLower(e.Name) == targetNFO {
				var meta tvshowNFO
				if readRemoteXML(ctx, fsys, e.Path, &meta) == nil {
					hasNFO = true
					item.ScrapeStatus = "nfo"
					if t := strings.TrimSpace(meta.Title); t != "" {
						item.Title = t
					}
					item.OriginalTitle = strings.TrimSpace(meta.OriginalTitle)
					if id := parseInt(meta.TMDBID); id > 0 {
						item.TMDBID = id
					}
					item.Plot = strings.TrimSpace(meta.Plot)
					item.Tagline = strings.TrimSpace(meta.Tagline)
					item.Director = strings.Join(cleanSlice(meta.Directors), "、")
					item.Rating = parseRating(meta)
					if yr := parseInt(meta.Year); yr > 0 {
						item.Year = yr
					}
					item.Premiered = firstNonEmpty(strings.TrimSpace(meta.Premiered), strings.TrimSpace(meta.ReleaseDate))
					item.Runtime = parsePositiveInt(meta.Runtime)
					item.Genres = cleanSlice(meta.Genres)
					item.Collection = strings.TrimSpace(meta.Set.Name)
					item.Actors = parseActors(meta)
				}
				break
			}
		}
		ep := model.EpisodeItem{
			ID:           hashID(itemID, v.Path),
			ItemID:       itemID,
			Season:       1,
			SeasonTitle:  "正片",
			Episode:      1,
			EpisodeTitle: item.Title,
			FilePath:     v.Path,
			FileName:     v.Name,
			ExtName:      strings.ToUpper(strings.TrimPrefix(ext, ".")),
			FileSize:     v.Size,
			ThumbPath:    backdrop,
			VersionLabel: detectVersionLabel(v.Name),
			DanmakuPath:  findRemoteDanmaku(entries, base),
			Subtitles:    findRemoteSidecarSubs(entries, base, 1, 1),
			LastModify:   v.ModTime.UnixMilli(),
		}
		item.Fingerprint = computeItemFingerprint([]model.EpisodeItem{ep})
		outItems = append(outItems, item)
		epMap[itemID] = []model.EpisodeItem{ep}
		hints[itemID] = ScrapeHint{CleanTitle: item.Title, HintYear: item.Year, HintTMDBID: item.TMDBID, HintIMDbID: parsed.IMDbID, HasNFO: hasNFO}
	}
	return outItems, epMap, hints, false, nil
}
