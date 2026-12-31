package local

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// ParsedMediaInfo 保存从目录名或文件名解析出的结构化媒体识别信息。
type ParsedMediaInfo struct {
	CleanTitle  string
	Year        int
	TMDBID      int
	IMDbID      string
	BangumiID   int
	Season      int     // -1 表示未显式指定
	Episode     float64 // < 0 表示未显式指定
	EpisodeEnd  float64 // > Episode 表示多集单文件结束集号（如 S01E01-E02）
	HasSeasonEp bool    // 是否命中明确季/集标记
	IsSpecial   bool    // 是否命中 SP/OVA/OAD/NCOP/NCED 等特别篇标记
}

var (
	reTMDBID = regexp.MustCompile(`(?i)[\{\[\(]\s*tmdb(?:id)?\s*[:=\-]\s*(\d+)\s*[\}\]\)]`)
	reIMDbID = regexp.MustCompile(`(?i)[\{\[\(]\s*imdb(?:id)?\s*[:=\-]\s*(tt\d{5,10})\s*[\}\]\)]`)
	reBGMID  = regexp.MustCompile(`(?i)[\{\[\(]\s*(?:bgm|bangumi)(?:id)?\s*[:=\-]\s*(\d+)\s*[\}\]\)]`)

	reBracketYear = regexp.MustCompile(`[\(\[（]((?:19|20)\d{2})[\)\]）]`)
	reSepYear     = regexp.MustCompile(`(?:^|[\s._\-])((?:19|20)\d{2})(?:$|[\s._\-])`)

	// 季目录识别：Season 1 / S01 / 第2季 / Specials / SP / OVA / OAD / 特典
	reSeasonDirNum  = regexp.MustCompile(`(?i)^(?:season[\s._\-]*(\d{1,2})|s(\d{1,2})|第\s*(\d{1,2})\s*季)$`)
	reSeasonDirSpec = regexp.MustCompile(`(?i)^(?:specials?|sp|ova|oad|extras?|bonus|特典|特别篇|番外)$`)
	// 只允许完整的括号说明，避免把 S01E01、Season 01 Movie 之类的作品名当成季目录。
	reSeasonDirLabel = regexp.MustCompile(`(?:\s*(?:\[[^\[\]]+\]|【[^【】]+】))+$`)

	// 文件名季集提取（均支持多集单文件范围，如 S01E01-E02 / S01E01E02 / 1x01-02 / EP01-02 / 第01-02集 / [01-02]）
	reParseSxxExx = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])S(\d{1,2})[\s._\-]?E(\d{1,3}(?:\.\d)?)(?:v\d)?(?:(?:[\s._\-~]+E?|E)(\d{1,3}(?:\.\d)?)(?:v\d)?)?(?:$|[\s._\-\]\)])`)
	reNumXNum     = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(\d{1,2})x(\d{1,3})(?:[\s\-~]+(?:\d{1,2}x)?(\d{1,3}))?(?:$|[\s._\-\]\)])`)
	reEPOnly      = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(?:EP|E)[\s._\-]?(\d{1,3}(?:\.\d)?)(?:v\d)?(?:[\s\-~]+(?:EP|E)?[\s._\-]?(\d{1,3}(?:\.\d)?)(?:v\d)?)?(?:$|[\s._\-\]\)])`)
	reCNSeason    = regexp.MustCompile(`第\s*(\d{1,2})\s*季`)
	reCNEpisode   = regexp.MustCompile(`第\s*(\d{1,3}(?:\.\d)?)(?:\s*[\-~至到]\s*(\d{1,3}(?:\.\d)?))?\s*[集话話回]`)
	reBracketEp   = regexp.MustCompile(`[\[\(【](\d{1,3}(?:\.\d)?)(?:v\d)?(?:[\-~](\d{1,3}(?:\.\d)?)(?:v\d)?)?[\]\)】]`)
	reDashEp      = regexp.MustCompile(`\s-\s*(\d{1,3}(?:\.\d)?)(?:v\d)?(?:[\-~](\d{1,3}(?:\.\d)?)(?:v\d)?)?(?:$|[\s.\[\(])`)
	reSpecialTag  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(?:sp|ova|oad|ncop|nced|pv|cm|menu|special|特典|番外)\d*(?:$|[\s._\-\]\)])`)

	// 字幕组前缀（方括号/中文方括号包裹在最开头）
	reLeadingGroup = regexp.MustCompile(`^(?:\[[^\]]{1,48}\]|【[^】]{1,48}】)[\s._\-]*`)
	// 末尾或中间常见编码/分辨率/音轨/来源/字幕标签（从第一个技术词开始截断）
	reTechCutoff  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(?:2160p|1080p|1080i|720p|480p|4k|uhd|hdr10\+?|hdr|dovi|dv|remux|bluray|bdrip|bdmv|webrip|web-dl|webdl|hdtv|dvdrip|x264|x265|h\.?264|h\.?265|hevc|avc|av1|10bit|8bit|hi10p|flac|aac|ac3|eac3|ddp|dts|truehd|atmos|chs|cht|jpsc|jptc|scjp|tcjp|gb|big5|简日|繁日|简中|繁中|双语|双字|内封|内嵌|外挂)(?:$|[\s._\-\]\)])`)
	reTrailingBr  = regexp.MustCompile(`[\[\(【][^\]\)】]*[\]\)】]\s*$`)
	rePureYear    = regexp.MustCompile(`^(?:19|20)\d{2}$`)
	reSingleAlpha = regexp.MustCompile(`^[A-Za-z0-9#]$`)
)

// ParseSeasonDirName 先剥离季名注释（如 Season 01 [01.化物语]），再按完整的季标记判断。
func ParseSeasonDirName(name string) (int, bool) {
	trimmed := strings.TrimSpace(name)
	if loc := reSeasonDirLabel.FindStringIndex(trimmed); loc != nil {
		trimmed = strings.TrimSpace(trimmed[:loc[0]])
	}
	if trimmed == "" {
		return 0, false
	}
	if reSeasonDirSpec.MatchString(trimmed) {
		return 0, true
	}
	if m := reSeasonDirNum.FindStringSubmatch(trimmed); len(m) == 4 {
		for _, g := range m[1:] {
			if g != "" {
				if n, err := strconv.Atoi(g); err == nil && n >= 0 {
					return n, true
				}
			}
		}
	}
	return 0, false
}

// enclosingSeason 沿篇章目录向上找最近的季，在剧集根目录处停止。显式文件名季号优先。
func enclosingSeason(seriesDir, dir string) (int, bool) {
	root := filepath.Clean(seriesDir)
	for dir = filepath.Clean(dir); dir != root; dir = filepath.Dir(dir) {
		if number, ok := ParseSeasonDirName(filepath.Base(dir)); ok {
			return number, true
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return 0, false
}

// RestoreSourceNumbers 切换剧集组时按文件名和最近的季目录恢复原始编号。
// 文件名没有集号时保留 NFO 或手动指定的编号，不按列表下标推测集号。
func RestoreSourceNumbers(root string, eps []model.EpisodeItem) {
	for i := range eps {
		ep := &eps[i]
		name := ep.FileName
		if name == "" {
			name = filepath.Base(ep.FilePath)
		}
		parsed := ParseMediaName(strings.TrimSuffix(name, filepath.Ext(name)))
		if parsed.Episode < 0 {
			continue
		}
		if parsed.Season >= 0 {
			ep.Season = parsed.Season
		} else if season, ok := enclosingSeason(root, filepath.Dir(ep.FilePath)); ok {
			ep.Season = season
		} else if filepath.Clean(filepath.Dir(ep.FilePath)) == filepath.Clean(root) {
			ep.Season = 1
		}
		ep.Episode, ep.EpisodeEnd = parsed.Episode, parsed.EpisodeEnd
	}
}

// IsGroupingDirName 判断目录名是否属于常见分组容器名（如 A / X / 2021 / 0-9）。
func IsGroupingDirName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false
	}
	if reSingleAlpha.MatchString(trimmed) || rePureYear.MatchString(trimmed) {
		return true
	}
	switch strings.ToLower(trimmed) {
	case "0-9", "a-z", "movies", "movie", "tv", "series", "anime", "bangumi", "电影", "剧集", "番剧", "动漫", "电视剧", "4k", "hdr", "remux":
		return true
	}
	return false
}

// validEpisodeRange 校验多集单文件的起止集号，仅允许严格递增且跨度不超过 24 集，防止误把年份或编码参数当集号。
func validEpisodeRange(start, end float64) float64 {
	if start >= 0 && end > start && end-start <= 24 {
		return end
	}
	return 0
}

// ParseMediaName 从目录名或视频文件名解析显式 ID、发行年份、季/集号与清洗后的干净片名。
func ParseMediaName(raw string) ParsedMediaInfo {
	info := ParsedMediaInfo{
		Season:  -1,
		Episode: -1,
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return info
	}

	// 1. 提取并剥离显式 ID（{tmdb-12345} / [tmdbid=12345] / {imdb-tt1234567} / {bgm-12345}）
	if m := reTMDBID.FindStringSubmatch(s); len(m) == 2 {
		if id, err := strconv.Atoi(m[1]); err == nil && id > 0 {
			info.TMDBID = id
		}
		s = reTMDBID.ReplaceAllString(s, " ")
	}
	if m := reIMDbID.FindStringSubmatch(s); len(m) == 2 {
		info.IMDbID = strings.ToLower(m[1])
		s = reIMDbID.ReplaceAllString(s, " ")
	}
	if m := reBGMID.FindStringSubmatch(s); len(m) == 2 {
		if id, err := strconv.Atoi(m[1]); err == nil && id > 0 {
			info.BangumiID = id
		}
		s = reBGMID.ReplaceAllString(s, " ")
	}

	// 2. 识别季/集号与特别篇标记（含多集单文件范围）
	if m := reParseSxxExx.FindStringSubmatch(s); len(m) >= 3 {
		info.Season, _ = strconv.Atoi(m[1])
		info.Episode, _ = strconv.ParseFloat(m[2], 64)
		if len(m) >= 4 && m[3] != "" {
			if end, err := strconv.ParseFloat(m[3], 64); err == nil {
				info.EpisodeEnd = validEpisodeRange(info.Episode, end)
			}
		}
		info.HasSeasonEp = true
		if info.Season == 0 {
			info.IsSpecial = true
		}
	} else if m := reNumXNum.FindStringSubmatch(s); len(m) >= 3 {
		info.Season, _ = strconv.Atoi(m[1])
		info.Episode, _ = strconv.ParseFloat(m[2], 64)
		if len(m) >= 4 && m[3] != "" {
			if end, err := strconv.ParseFloat(m[3], 64); err == nil {
				info.EpisodeEnd = validEpisodeRange(info.Episode, end)
			}
		}
		info.HasSeasonEp = true
	} else if m := reCNEpisode.FindStringSubmatch(s); len(m) >= 2 {
		info.Episode, _ = strconv.ParseFloat(m[1], 64)
		if len(m) >= 3 && m[2] != "" {
			if end, err := strconv.ParseFloat(m[2], 64); err == nil {
				info.EpisodeEnd = validEpisodeRange(info.Episode, end)
			}
		}
		info.HasSeasonEp = true
	} else if m := reEPOnly.FindStringSubmatch(s); len(m) >= 2 {
		info.Episode, _ = strconv.ParseFloat(m[1], 64)
		if len(m) >= 3 && m[2] != "" {
			if end, err := strconv.ParseFloat(m[2], 64); err == nil {
				info.EpisodeEnd = validEpisodeRange(info.Episode, end)
			}
		}
		info.HasSeasonEp = true
	} else if m := reDashEp.FindStringSubmatch(s); len(m) >= 2 {
		info.Episode, _ = strconv.ParseFloat(m[1], 64)
		if len(m) >= 3 && m[2] != "" {
			if end, err := strconv.ParseFloat(m[2], 64); err == nil {
				info.EpisodeEnd = validEpisodeRange(info.Episode, end)
			}
		}
		info.HasSeasonEp = true
	} else {
		// 扫描方括号集数 [01] 或 [01-02]，排除年份与常见分辨率
		for _, m := range reBracketEp.FindAllStringSubmatch(s, -1) {
			if len(m) >= 2 {
				val, err := strconv.ParseFloat(m[1], 64)
				if err == nil && val >= 0 && val <= 999 {
					info.Episode = val
					if len(m) >= 3 && m[2] != "" {
						if end, endErr := strconv.ParseFloat(m[2], 64); endErr == nil {
							info.EpisodeEnd = validEpisodeRange(info.Episode, end)
						}
					}
					info.HasSeasonEp = true
					break
				}
			}
		}
	}
	if info.Season < 0 {
		if m := reCNSeason.FindStringSubmatch(s); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n >= 0 {
				info.Season = n
			}
		}
	}
	if reSpecialTag.MatchString(s) {
		info.IsSpecial = true
		if info.Season < 0 {
			info.Season = 0
		}
	}

	// 3. 提取发行年份：优先括号年份并取右侧最后一个合法年份，避免《2001太空漫游 (1968)》《1917 (2019)》误判
	maxYear := time.Now().Year() + 1
	if all := reBracketYear.FindAllStringSubmatchIndex(s, -1); len(all) > 0 {
		for i := len(all) - 1; i >= 0; i-- {
			loc := all[i]
			yr, _ := strconv.Atoi(s[loc[2]:loc[3]])
			if yr >= 1900 && yr <= maxYear {
				info.Year = yr
				// 仅当括号年份不在字符串最开头时剥离
				if loc[0] > 0 {
					s = s[:loc[0]] + " " + s[loc[1]:]
				}
				break
			}
		}
	}
	if info.Year == 0 {
		if all := reSepYear.FindAllStringSubmatchIndex(s, -1); len(all) > 0 {
			for i := len(all) - 1; i >= 0; i-- {
				loc := all[i]
				// 年份位于标题最开头（如 "1917 4K" / "2049"）保留为片名，不误提取
				if loc[2] == 0 {
					continue
				}
				yr, _ := strconv.Atoi(s[loc[2]:loc[3]])
				if yr >= 1900 && yr <= maxYear {
					info.Year = yr
					s = s[:loc[2]] + " " + s[loc[3]:]
					break
				}
			}
		}
	}

	// 4. 清洗标题：去掉开头字幕组标签、季集号之后的技术参数与多余分隔符
	cleaned := s
	for reLeadingGroup.MatchString(cleaned) {
		next := reLeadingGroup.ReplaceAllString(cleaned, "")
		if strings.TrimSpace(next) == "" {
			break
		}
		cleaned = next
	}
	// 从第一个季集标记或技术编码词处截断后缀
	cutIdx := len(cleaned)
	for _, re := range []*regexp.Regexp{reParseSxxExx, reNumXNum, reEPOnly, reDashEp, reTechCutoff} {
		if loc := re.FindStringIndex(cleaned); loc != nil && loc[0] > 0 && loc[0] < cutIdx {
			cutIdx = loc[0]
		}
	}
	cleaned = cleaned[:cutIdx]
	for reTrailingBr.MatchString(cleaned) {
		next := strings.TrimSpace(reTrailingBr.ReplaceAllString(cleaned, ""))
		if next == "" {
			break
		}
		cleaned = next
	}

	cleaned = strings.NewReplacer(".", " ", "_", " ").Replace(cleaned)
	cleaned = strings.Trim(cleaned, " -_·—")
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if cleaned == "" {
		cleaned = strings.TrimSpace(raw)
	}
	info.CleanTitle = cleaned
	return info
}

// AreSameMovieMultiVersion 判断同目录的多个视频文件是否属于同一部电影的多版本（如 4K / 1080p / HDR / 国粤语），
// 避免将多版本电影误判为剧集。
func AreSameMovieMultiVersion(fileNames []string) bool {
	if len(fileNames) < 2 || len(fileNames) > 6 {
		return false
	}
	var baseTitle string
	for _, fn := range fileNames {
		ext := filepath.Ext(fn)
		stem := strings.TrimSuffix(fn, ext)
		parsed := ParseMediaName(stem)
		if parsed.HasSeasonEp {
			return false
		}
		norm := strings.ToLower(strings.TrimSpace(parsed.CleanTitle))
		if norm == "" {
			return false
		}
		if baseTitle == "" {
			baseTitle = norm
		} else if norm != baseTitle {
			return false
		}
	}
	return baseTitle != ""
}

// FindSidecarSubtitlesEnhanced 三级外挂字幕关联：
// L1 同目录视频基础名前缀匹配；
// L2 Subs / Subtitles / 字幕 子目录匹配；
// L3 剧集同目录按 (Season, Episode) 兜底匹配（兼容字幕组视频与字幕文件名不一致场景）。
func FindSidecarSubtitlesEnhanced(dir, videoBase string, season int, episode float64, uniqueEpInDir bool) []model.SubtitleTrack {
	tracks := make([]model.SubtitleTrack, 0)
	seen := map[string]bool{}
	lowBase := strings.ToLower(videoBase)

	addSub := func(fullPath, name, tag string) {
		if seen[fullPath] {
			return
		}
		seen[fullPath] = true
		ext := strings.ToLower(filepath.Ext(name))
		lang := detectSubLang(tag)
		title := tag
		if title == "" {
			title = strings.TrimPrefix(strings.ToUpper(ext), ".")
		}
		tracks = append(tracks, model.SubtitleTrack{
			Title:    title,
			Language: lang,
			Format:   strings.TrimPrefix(strings.ToUpper(ext), "."),
			FilePath: fullPath,
		})
	}

	// L1：同目录前缀匹配，并顺手收集未命中的字幕供 L3 兜底
	entries, err := os.ReadDir(dir)
	var unmatchedSubs []string
	if err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if !model.IsSubtitleExtension(ext) {
				continue
			}
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			lowStem := strings.ToLower(stem)
			fullPath := filepath.Join(dir, name)
			if lowStem == lowBase || strings.HasPrefix(lowStem, lowBase+".") || strings.HasPrefix(lowStem, lowBase+"_") || strings.HasPrefix(lowStem, lowBase+"-") {
				tag := strings.TrimLeft(stem[len(videoBase):], "._- ")
				addSub(fullPath, name, tag)
			} else {
				unmatchedSubs = append(unmatchedSubs, name)
			}
		}
	}

	// L2：从当前目录已读取的 entries 中查找常见字幕子目录（避免在大小写不敏感文件系统重复扫描，并减少多余 syscall）
	for _, dirEntry := range entries {
		if !dirEntry.IsDir() {
			continue
		}
		dName := dirEntry.Name()
		if !strings.EqualFold(dName, "subs") && !strings.EqualFold(dName, "subtitles") && dName != "字幕" {
			continue
		}
		subDir := filepath.Join(dir, dName)
		subEntries, subErr := os.ReadDir(subDir)
		if subErr != nil {
			continue
		}
		for _, e := range subEntries {
			if e.IsDir() {
				// 支持 Subs/<videoBase>/*.srt 结构
				if strings.EqualFold(e.Name(), videoBase) {
					nestedDir := filepath.Join(subDir, e.Name())
					if nestedEntries, nErr := os.ReadDir(nestedDir); nErr == nil {
						for _, ne := range nestedEntries {
							if ne.IsDir() {
								continue
							}
							nExt := strings.ToLower(filepath.Ext(ne.Name()))
							if !model.IsSubtitleExtension(nExt) {
								continue
							}
							tag := strings.TrimSuffix(ne.Name(), filepath.Ext(ne.Name()))
							addSub(filepath.Join(nestedDir, ne.Name()), ne.Name(), tag)
						}
					}
				}
				continue
			}
			name := e.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if !model.IsSubtitleExtension(ext) {
				continue
			}
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			lowStem := strings.ToLower(stem)
			if lowStem == lowBase || strings.HasPrefix(lowStem, lowBase+".") || strings.HasPrefix(lowStem, lowBase+"_") || strings.HasPrefix(lowStem, lowBase+"-") {
				tag := strings.TrimLeft(stem[len(videoBase):], "._- ")
				addSub(filepath.Join(subDir, name), name, tag)
			}
		}
	}

	// L3：剧集同目录按 (Season, Episode) 兜底关联（仅当该季集在目录内唯一时启用，防止多版本错配）
	if uniqueEpInDir && episode > 0 && len(unmatchedSubs) > 0 {
		for _, name := range unmatchedSubs {
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			parsed := ParseMediaName(stem)
			if !parsed.HasSeasonEp || parsed.Episode != episode {
				continue
			}
			// 若字幕显式标注了季号，需与视频季号一致；未标注季号则默认同季匹配
			if parsed.Season >= 0 && parsed.Season != season {
				continue
			}
			addSub(filepath.Join(dir, name), name, stem)
		}
	}

	return tracks
}

// computeItemFingerprint 基于文件路径、大小与修改时间生成轻量增量指纹，零读取视频流内容。
func computeItemFingerprint(eps []model.EpisodeItem) string {
	parts := make([]string, 0, len(eps))
	for _, ep := range eps {
		parts = append(parts, fmt.Sprintf("%s|%d|%d", ep.FilePath, ep.FileSize, ep.LastModify))
	}
	sort.Strings(parts)
	return hashID(parts...)
}

// parseUnscrapedDir 针对无 .nfo 的目录执行透明容器穿透与电影/剧集边界识别：
// - 含季子目录（Season 01 / Specials 等）→ 整目录作为一部剧集（skipDir=true）；
// - 无季子目录且无直接视频 → 纯分组容器目录（如 A/、2021/），透明跳过继续向下递归（skipDir=false）；
// - 直接含带集数标记的视频 → 剧集；
// - 直接含 1 个视频或同片多版本视频 → 电影（若目录本身是分组名如 A/2021，则以视频文件名作片名）；
// - 直接平铺多部不同电影文件（如 2021/阿凡达.mkv、2021/沙丘.mkv）→ 拆分为多部独立电影。
func parseUnscrapedDir(ctx context.Context, sourceID, dirPath string) (
	items []model.MediaItem,
	epMap map[string][]model.EpisodeItem,
	hints map[string]ScrapeHint,
	skipDir bool,
	err error,
) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, nil, nil, false, err
	}

	var seasonSubDirs []string
	var directVideos []fs.DirEntry
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, false, err
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == "@eaDir" || name == "#recycle" {
			continue
		}
		if e.IsDir() {
			if _, ok := ParseSeasonDirName(name); ok {
				seasonSubDirs = append(seasonSubDirs, filepath.Join(dirPath, name))
			}
			continue
		}
		if videoExts[strings.ToLower(filepath.Ext(name))] {
			directVideos = append(directVideos, e)
		}
	}

	// 纯分组容器目录（例如 A/、X/、2021/、电影/4K/）：透明穿透继续向下递归
	if len(seasonSubDirs) == 0 && len(directVideos) == 0 {
		return nil, nil, nil, false, nil
	}

	epMap = make(map[string][]model.EpisodeItem)
	hints = make(map[string]ScrapeHint)
	dirName := filepath.Base(dirPath)
	dirParsed := ParseMediaName(dirName)

	// 情况 A：包含季子目录（如 X/某番 (2026)/Season 1/...）→ 整个 dirPath 为剧集根目录
	if len(seasonSubDirs) > 0 {
		itemID := hashID(sourceID, dirPath)
		eps := make([]model.EpisodeItem, 0)
		var latestMod int64
		walkErr := filepath.WalkDir(dirPath, func(p string, d fs.DirEntry, wErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if wErr != nil {
				return wErr
			}
			if d.IsDir() {
				dn := d.Name()
				if strings.HasPrefix(dn, ".") || dn == "@eaDir" || dn == "#recycle" ||
					strings.EqualFold(dn, "subs") || strings.EqualFold(dn, "subtitles") || dn == "字幕" {
					return filepath.SkipDir
				}
				return nil
			}
			if !videoExts[strings.ToLower(filepath.Ext(d.Name()))] {
				return nil
			}
			info, iErr := d.Info()
			if iErr != nil {
				return iErr
			}
			ep := buildUnscrapedEpisode(itemID, dirPath, p, info)
			eps = append(eps, ep)
			if info.ModTime().UnixMilli() > latestMod {
				latestMod = info.ModTime().UnixMilli()
			}
			return nil
		})
		if walkErr != nil {
			return nil, nil, nil, false, walkErr
		}
		if len(eps) == 0 {
			return nil, nil, nil, true, nil
		}
		sortEpisodes(eps)
		if latestMod == 0 {
			latestMod = time.Now().UnixMilli()
		}
		item := model.MediaItem{
			ID:            itemID,
			SourceID:      sourceID,
			SourceType:    model.SourceLocal,
			MediaType:     "series",
			Title:         dirParsed.CleanTitle,
			Year:          dirParsed.Year,
			TMDBID:        dirParsed.TMDBID,
			DirPath:       dirPath,
			PosterPath:    findArtwork(dirPath, []string{"poster.jpg", "poster.png", "poster.webp", "poster.gif", "folder.jpg", "folder.webp", "folder.gif", "cover.jpg", "cover.webp", "cover.gif"}),
			BackdropPath:  findArtwork(dirPath, []string{"fanart.jpg", "fanart.png", "fanart.webp", "fanart.gif", "backdrop.jpg", "backdrop.webp", "backdrop.gif"}),
			LogoPath:      findArtwork(dirPath, []string{"clearlogo.png", "logo.png"}),
			TotalEpisodes: len(eps),
			EpisodeCount:  len(eps),
			UpdatedAt:     latestMod,
			Fingerprint:   computeItemFingerprint(eps),
		}
		items = append(items, item)
		epMap[itemID] = eps
		hints[itemID] = ScrapeHint{
			CleanTitle: dirParsed.CleanTitle,
			HintYear:   dirParsed.Year,
			HintTMDBID: dirParsed.TMDBID,
			HintIMDbID: dirParsed.IMDbID,
		}
		return items, epMap, hints, true, nil
	}

	// 以下为无季子目录、直接含视频文件的场景
	videoNames := make([]string, 0, len(directVideos))
	seasonEpHits := 0
	for _, v := range directVideos {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, false, err
		}
		videoNames = append(videoNames, v.Name())
		stem := strings.TrimSuffix(v.Name(), filepath.Ext(v.Name()))
		if ParseMediaName(stem).HasSeasonEp {
			seasonEpHits++
		}
	}

	// 情况 B：同目录视频命中集数特征（如 A/某番/[01].mkv, [02].mkv 或单文件 S01E01）→ 剧集
	isSeriesByFiles := (len(directVideos) >= 2 && seasonEpHits >= 2) ||
		(len(directVideos) == 1 && ParseMediaName(strings.TrimSuffix(videoNames[0], filepath.Ext(videoNames[0]))).HasSeasonEp)
	if isSeriesByFiles {
		itemID := hashID(sourceID, dirPath)
		eps := make([]model.EpisodeItem, 0, len(directVideos))
		var latestMod int64
		for _, v := range directVideos {
			if err := ctx.Err(); err != nil {
				return nil, nil, nil, false, err
			}
			info, iErr := v.Info()
			if iErr != nil {
				return nil, nil, nil, false, iErr
			}
			ep := buildUnscrapedEpisode(itemID, dirPath, filepath.Join(dirPath, v.Name()), info)
			eps = append(eps, ep)
			if info.ModTime().UnixMilli() > latestMod {
				latestMod = info.ModTime().UnixMilli()
			}
		}
		sortEpisodes(eps)
		// 若目录本身是分组名（如 A/、2021/），片名从首个视频清洗提取，绝不把分组名当片名
		titleHint := dirParsed
		if IsGroupingDirName(dirName) {
			firstStem := strings.TrimSuffix(videoNames[0], filepath.Ext(videoNames[0]))
			titleHint = ParseMediaName(firstStem)
		}
		if latestMod == 0 {
			latestMod = time.Now().UnixMilli()
		}
		item := model.MediaItem{
			ID:            itemID,
			SourceID:      sourceID,
			SourceType:    model.SourceLocal,
			MediaType:     "series",
			Title:         titleHint.CleanTitle,
			Year:          titleHint.Year,
			TMDBID:        titleHint.TMDBID,
			DirPath:       dirPath,
			PosterPath:    findArtwork(dirPath, []string{"poster.jpg", "poster.png", "poster.webp", "poster.gif", "folder.jpg", "folder.webp", "folder.gif", "cover.jpg", "cover.webp", "cover.gif"}),
			BackdropPath:  findArtwork(dirPath, []string{"fanart.jpg", "fanart.png", "fanart.webp", "fanart.gif", "backdrop.jpg", "backdrop.webp", "backdrop.gif"}),
			LogoPath:      findArtwork(dirPath, []string{"clearlogo.png", "logo.png"}),
			TotalEpisodes: len(eps),
			EpisodeCount:  len(eps),
			UpdatedAt:     latestMod,
			Fingerprint:   computeItemFingerprint(eps),
		}
		items = append(items, item)
		epMap[itemID] = eps
		hints[itemID] = ScrapeHint{
			CleanTitle: titleHint.CleanTitle,
			HintYear:   titleHint.Year,
			HintTMDBID: titleHint.TMDBID,
			HintIMDbID: titleHint.IMDbID,
		}
		return items, epMap, hints, !IsGroupingDirName(dirName), nil
	}

	// 情况 C：单视频或同片多版本电影（如 A/阿凡达/阿凡达.mkv、2021/阿凡达/4K+1080p）→ 单部电影
	if len(directVideos) == 1 || AreSameMovieMultiVersion(videoNames) {
		firstStem := strings.TrimSuffix(videoNames[0], filepath.Ext(videoNames[0]))
		fileParsed := ParseMediaName(firstStem)
		// 仅当目录不是分组容器名（如 A / 2021）时优先取目录名，否则取视频文件名
		titleHint := dirParsed
		if IsGroupingDirName(dirName) {
			titleHint = fileParsed
		} else {
			if titleHint.Year == 0 {
				titleHint.Year = fileParsed.Year
			}
			if titleHint.TMDBID == 0 {
				titleHint.TMDBID = fileParsed.TMDBID
			}
			if titleHint.IMDbID == "" {
				titleHint.IMDbID = fileParsed.IMDbID
			}
		}

		// 若放在分组目录（如 2021/阿凡达.mkv），按文件路径生成唯一 ID，避免与同目录其他子目录冲突
		idAnchor := dirPath
		if IsGroupingDirName(dirName) {
			idAnchor = filepath.Join(dirPath, directVideos[0].Name())
		}
		itemID := hashID(sourceID, dirPath)
		if idAnchor != dirPath {
			itemID = hashID(sourceID, "movie", idAnchor)
		}
		eps := make([]model.EpisodeItem, 0, len(directVideos))
		var latestMod int64
		for _, v := range directVideos {
			if err := ctx.Err(); err != nil {
				return nil, nil, nil, false, err
			}
			info, iErr := v.Info()
			if iErr != nil {
				return nil, nil, nil, false, iErr
			}
			vp := filepath.Join(dirPath, v.Name())
			ext := filepath.Ext(v.Name())
			base := strings.TrimSuffix(v.Name(), ext)
			eps = append(eps, model.EpisodeItem{
				ID:           hashID(itemID, vp),
				ItemID:       itemID,
				Season:       1,
				SeasonTitle:  "正片",
				Episode:      1,
				EpisodeTitle: titleHint.CleanTitle,
				FilePath:     vp,
				FileName:     v.Name(),
				ExtName:      strings.ToUpper(strings.TrimPrefix(ext, ".")),
				FileSize:     info.Size(),
				ThumbPath:    findThumb(dirPath, base),
				VersionLabel: detectVersionLabel(v.Name()),
				DanmakuPath:  findDanmakuXML(dirPath, base),
				Subtitles:    FindSidecarSubtitlesEnhanced(dirPath, base, 1, 1, false),
				LastModify:   info.ModTime().UnixMilli(),
			})
			if info.ModTime().UnixMilli() > latestMod {
				latestMod = info.ModTime().UnixMilli()
			}
		}
		if latestMod == 0 {
			latestMod = time.Now().UnixMilli()
		}
		item := model.MediaItem{
			ID:            itemID,
			SourceID:      sourceID,
			SourceType:    model.SourceLocal,
			MediaType:     "movie",
			Title:         titleHint.CleanTitle,
			Year:          titleHint.Year,
			TMDBID:        titleHint.TMDBID,
			DirPath:       dirPath,
			PosterPath:    findArtwork(dirPath, []string{"poster.jpg", "poster.png", "poster.webp", "poster.gif", "folder.jpg", "folder.webp", "folder.gif", "cover.jpg", "cover.webp", "cover.gif"}),
			BackdropPath:  findArtwork(dirPath, []string{"fanart.jpg", "fanart.png", "fanart.webp", "fanart.gif", "backdrop.jpg", "backdrop.webp", "backdrop.gif"}),
			LogoPath:      findArtwork(dirPath, []string{"clearlogo.png", "logo.png"}),
			TotalEpisodes: 1,
			EpisodeCount:  len(eps),
			UpdatedAt:     latestMod,
			Fingerprint:   computeItemFingerprint(eps),
		}
		items = append(items, item)
		epMap[itemID] = eps
		hints[itemID] = ScrapeHint{
			CleanTitle: titleHint.CleanTitle,
			HintYear:   titleHint.Year,
			HintTMDBID: titleHint.TMDBID,
			HintIMDbID: titleHint.IMDbID,
		}
		return items, epMap, hints, !IsGroupingDirName(dirName), nil
	}

	// 情况 D：目录内直接平铺了多部不同电影文件（如 2021/阿凡达.mkv、2021/沙丘.mkv）→ 逐文件拆分为独立电影
	for _, v := range directVideos {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, false, err
		}
		info, iErr := v.Info()
		if iErr != nil {
			return nil, nil, nil, false, iErr
		}
		vp := filepath.Join(dirPath, v.Name())
		ext := filepath.Ext(v.Name())
		base := strings.TrimSuffix(v.Name(), ext)
		parsed := ParseMediaName(base)
		itemID := hashID(sourceID, "movie", vp)
		ep := model.EpisodeItem{
			ID:           hashID(itemID, vp),
			ItemID:       itemID,
			Season:       1,
			SeasonTitle:  "正片",
			Episode:      1,
			EpisodeTitle: parsed.CleanTitle,
			FilePath:     vp,
			FileName:     v.Name(),
			ExtName:      strings.ToUpper(strings.TrimPrefix(ext, ".")),
			FileSize:     info.Size(),
			ThumbPath:    findThumb(dirPath, base),
			VersionLabel: detectVersionLabel(v.Name()),
			DanmakuPath:  findDanmakuXML(dirPath, base),
			Subtitles:    FindSidecarSubtitlesEnhanced(dirPath, base, 1, 1, false),
			LastModify:   info.ModTime().UnixMilli(),
		}
		eps := []model.EpisodeItem{ep}
		item := model.MediaItem{
			ID:            itemID,
			SourceID:      sourceID,
			SourceType:    model.SourceLocal,
			MediaType:     "movie",
			Title:         parsed.CleanTitle,
			Year:          parsed.Year,
			TMDBID:        parsed.TMDBID,
			DirPath:       dirPath,
			PosterPath:    findArtwork(dirPath, []string{base + "-poster"}),
			BackdropPath:  findArtwork(dirPath, []string{base + "-fanart", base + "-backdrop"}),
			LogoPath:      findArtwork(dirPath, []string{base + "-clearlogo", base + "-logo"}),
			TotalEpisodes: 1,
			EpisodeCount:  1,
			UpdatedAt:     info.ModTime().UnixMilli(),
			Fingerprint:   computeItemFingerprint(eps),
		}
		// 扫描同目录下匹配 <视频名>-fanart* 的多张背景图，供详情页轮播
		var extraBackdrops []string
		if item.BackdropPath != "" {
			extraBackdrops = append(extraBackdrops, item.BackdropPath)
		}
		if dirEntries, rdErr := os.ReadDir(dirPath); rdErr == nil {
			fanartPrefix := strings.ToLower(base + "-fanart")
			backdropPrefix := strings.ToLower(base + "-backdrop")
			for _, de := range dirEntries {
				if de.IsDir() {
					continue
				}
				dExt := strings.ToLower(filepath.Ext(de.Name()))
				if dExt != ".jpg" && dExt != ".jpeg" && dExt != ".png" && dExt != ".webp" && dExt != ".gif" {
					continue
				}
				dStem := strings.ToLower(strings.TrimSuffix(de.Name(), filepath.Ext(de.Name())))
				if strings.HasPrefix(dStem, fanartPrefix) || strings.HasPrefix(dStem, backdropPrefix) {
					full := filepath.Join(dirPath, de.Name())
					if full != item.BackdropPath {
						extraBackdrops = append(extraBackdrops, full)
					}
				}
			}
		}
		if len(extraBackdrops) > 0 {
			if item.BackdropPath == "" {
				item.BackdropPath = extraBackdrops[0]
			}
			item.BackdropPaths = extraBackdrops
		}
		// 若存在同视频名前缀的 <视频名>.nfo，解析其元数据并标记为已含 NFO
		sidecarNFO := filepath.Join(dirPath, base+".nfo")
		if fileExists(sidecarNFO) {
			var mn tvshowNFO
			if readXMLFile(sidecarNFO, &mn) == nil {
				if t := strings.TrimSpace(mn.Title); t != "" {
					item.Title = t
				}
				if ot := strings.TrimSpace(mn.OriginalTitle); ot != "" {
					item.OriginalTitle = ot
				}
				item.Tagline = strings.TrimSpace(mn.Tagline)
				item.Director = strings.Join(cleanSlice(mn.Directors), "、")
				if p := strings.TrimSpace(mn.Plot); p != "" {
					item.Plot = p
				}
				if r := parseRating(mn); r > 0 {
					item.Rating = r
				}
				if pr := firstNonEmpty(strings.TrimSpace(mn.Premiered), strings.TrimSpace(mn.ReleaseDate)); pr != "" {
					item.Premiered = pr
				}
				if y := parseInt(mn.Year); y > 0 {
					item.Year = y
				} else if item.Year == 0 && len(item.Premiered) >= 4 {
					item.Year = parseInt(item.Premiered[:4])
				}
				if rt := parsePositiveInt(mn.Runtime); rt > 0 {
					item.Runtime = rt
				}
				if len(mn.Genres) > 0 {
					item.Genres = cleanSlice(mn.Genres)
				}
				if tid := parseInt(mn.TMDBID); tid > 0 {
					item.TMDBID = tid
				}
				item.ScrapeStatus = "nfo"
				eps[0].EpisodeTitle = item.Title
				eps[0].Overview = item.Plot
				eps[0].Aired = item.Premiered
				eps[0].Runtime = formatRuntime(item.Runtime)
			}
		}
		items = append(items, item)
		epMap[itemID] = eps
		hints[itemID] = ScrapeHint{
			CleanTitle: parsed.CleanTitle,
			HintYear:   parsed.Year,
			HintTMDBID: parsed.TMDBID,
			HintIMDbID: parsed.IMDbID,
		}
	}
	// 平铺电影目录可能同时还有子目录，不 skipDir，继续向下遍历
	return items, epMap, hints, false, nil
}

func buildUnscrapedEpisode(itemID, seriesDir, videoPath string, info fs.FileInfo) model.EpisodeItem {
	fileName := filepath.Base(videoPath)
	ext := filepath.Ext(fileName)
	base := strings.TrimSuffix(fileName, ext)
	dir := filepath.Dir(videoPath)

	parsed := ParseMediaName(base)
	season := parsed.Season
	if season < 0 {
		if s, ok := enclosingSeason(seriesDir, dir); ok {
			season = s
		} else {
			season = 1
		}
	}
	epNum := parsed.Episode
	if epNum < 0 {
		epNum = 1
	}
	epEnd := parsed.EpisodeEnd

	seasonTitle := fmt.Sprintf("第 %d 季", season)
	if season == 0 {
		seasonTitle = "特别篇"
	}
	epTitle := base
	if epEnd > epNum {
		epTitle = fmt.Sprintf("第 %g-%g 集", epNum, epEnd)
	} else if epNum > 0 {
		epTitle = fmt.Sprintf("第 %g 集", epNum)
	}

	return model.EpisodeItem{
		ID:           hashID(itemID, videoPath),
		ItemID:       itemID,
		Season:       season,
		SeasonTitle:  seasonTitle,
		Episode:      epNum,
		EpisodeEnd:   epEnd,
		EpisodeTitle: epTitle,
		FilePath:     videoPath,
		FileName:     fileName,
		ExtName:      strings.ToUpper(strings.TrimPrefix(ext, ".")),
		FileSize:     info.Size(),
		ThumbPath:    findThumb(dir, base),
		VersionLabel: detectVersionLabel(fileName),
		DanmakuPath:  findDanmakuXML(dir, base),
		Subtitles:    FindSidecarSubtitlesEnhanced(dir, base, season, epNum, true),
		LastModify:   info.ModTime().UnixMilli(),
	}
}

func sortEpisodes(eps []model.EpisodeItem) {
	sort.Slice(eps, func(i, j int) bool {
		if eps[i].Season != eps[j].Season {
			return eps[i].Season < eps[j].Season
		}
		if eps[i].Episode != eps[j].Episode {
			return eps[i].Episode < eps[j].Episode
		}
		return eps[i].FileName < eps[j].FileName
	})
}
