package downloader

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/siongui/gojianfan"
	"github.com/wushuo894/ani-kino/internal/paths"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	DefaultMovieTemplate  = "${initial}/${title} (${year})/${filename}"
	DefaultSeriesTemplate = "${initial}/${title} (${year})/Season ${season00}/${filename}"
)

// TemplateVars 描述下载路径模板支持的所有 ${...} 变量。
type TemplateVars struct {
	Source        string
	Title         string
	OriginalTitle string
	Year          int
	Season        int
	Episode       float64
	EpisodeTitle  string
	Resolution    string
	VideoRange    string
	FileName      string
	Ext           string
}

var (
	invalidFileCharsRe = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)
	multiSpaceRe       = regexp.MustCompile(`\s{2,}`)
	emptyParensRe      = regexp.MustCompile(`\s*(\(\s*\)|\[\s*\]|（\s*）)`)
	placeholderRe      = regexp.MustCompile(`\$\{([a-zA-Z0-9_]+)\}`)
)

// DefaultDownloadDir 返回系统下载目录下的 AniKino 子目录。
func DefaultDownloadDir() string {
	if dir, err := paths.DownloadsDir(); err == nil {
		return filepath.Join(dir, "AniKino")
	}
	// 系统目录不可用时使用用户主目录内的应用专用目录。
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "AniKino-Downloads")
}

// TitleInitial 提取作品标题的分类首字母（英文取大写 A-Z，中文简繁体按拼音首字母取 A-Z，其余归 #）。
func TitleInitial(title string) string {
	s := strings.TrimSpace(title)
	if s == "" {
		return "#"
	}
	// 跳过开头常见的括号/书名号等标点
	var first rune
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			first = r
			break
		}
	}
	if first == 0 {
		return "#"
	}
	if first >= 'a' && first <= 'z' {
		return string(first - 'a' + 'A')
	}
	if first >= 'A' && first <= 'Z' {
		return string(first)
	}
	if first >= '0' && first <= '9' {
		return "#"
	}

	// 中文简繁体统一转简体后按 GBK 一级汉字拼音区位码表映射首字母
	simplified := gojianfan.T2S(string(first))
	gbkBytes, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(simplified))
	if err != nil || len(gbkBytes) < 2 {
		return "#"
	}
	code := int(gbkBytes[0])*256 + int(gbkBytes[1])
	// 标准 GB2312 一级汉字拼音首字母边界值（A-Z，不含 I/U/V）
	bounds := []struct {
		code   int
		letter string
	}{
		{0xB0A1, "A"}, {0xB0C5, "B"}, {0xB2C1, "C"}, {0xB4EE, "D"},
		{0xB6EA, "E"}, {0xB7A2, "F"}, {0xB8C1, "G"}, {0xB9FE, "H"},
		{0xBBF7, "J"}, {0xBFA6, "K"}, {0xC0AC, "L"}, {0xC2E8, "M"},
		{0xC4C3, "N"}, {0xC5B6, "O"}, {0xC5BE, "P"}, {0xC6DA, "Q"},
		{0xC8BB, "R"}, {0xC8F6, "S"}, {0xCBFA, "T"}, {0xCDDA, "W"},
		{0xCEF4, "X"}, {0xD1B9, "Y"}, {0xD4D1, "Z"},
	}
	if code < bounds[0].code || code > 0xD7F9 {
		return "#"
	}
	for i := len(bounds) - 1; i >= 0; i-- {
		if code >= bounds[i].code {
			return bounds[i].letter
		}
	}
	return "#"
}

// SanitizeSegment 将单个目录名或文件名片段中的非法字符清洗为安全字符。
func SanitizeSegment(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = invalidFileCharsRe.ReplaceAllString(s, "_")
	s = multiSpaceRe.ReplaceAllString(s, " ")
	s = strings.Trim(s, ". ")
	if s == "." || s == ".." {
		return "_"
	}
	return s
}

func formatEpisodeNumber(ep float64, pad bool) string {
	if ep <= 0 {
		if pad {
			return "00"
		}
		return "0"
	}
	if math.Abs(ep-math.Round(ep)) < 1e-6 {
		n := int(math.Round(ep))
		if pad {
			return fmt.Sprintf("%02d", n)
		}
		return strconv.Itoa(n)
	}
	s := strconv.FormatFloat(ep, 'f', -1, 64)
	if pad && ep < 10 {
		return "0" + s
	}
	return s
}

func resolveExt(fileName, ext string) string {
	e := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if e != "" {
		return SanitizeSegment(e)
	}
	fromName := strings.TrimPrefix(strings.ToLower(filepath.Ext(strings.TrimSpace(fileName))), ".")
	if fromName != "" {
		return SanitizeSegment(fromName)
	}
	return "mkv"
}

func buildFallbackFileName(vars TemplateVars, ext string) string {
	base := SanitizeSegment(vars.Title)
	if base == "" {
		base = "video"
	}
	if vars.Season > 0 || vars.Episode > 0 {
		epTag := fmt.Sprintf("S%02dE%s", max(vars.Season, 1), formatEpisodeNumber(vars.Episode, true))
		epTitle := SanitizeSegment(vars.EpisodeTitle)
		if epTitle != "" && epTitle != base {
			return fmt.Sprintf("%s - %s - %s.%s", base, epTag, epTitle, ext)
		}
		return fmt.Sprintf("%s - %s.%s", base, epTag, ext)
	}
	if vars.Year > 0 {
		return fmt.Sprintf("%s (%d).%s", base, vars.Year, ext)
	}
	return fmt.Sprintf("%s.%s", base, ext)
}

// ResolveSavePath 按下载根目录与含 ${...} 占位符的相对路径模板渲染最终本地落盘路径，并严格校验防路径穿越。
func ResolveSavePath(rootDir, tmpl string, isMovie bool, vars TemplateVars) (string, error) {
	baseDir := strings.TrimSpace(rootDir)
	if baseDir == "" {
		baseDir = DefaultDownloadDir()
	}
	absRoot, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("解析下载根目录失败：%w", err)
	}

	rawTmpl := strings.TrimSpace(tmpl)
	if rawTmpl == "" {
		if isMovie {
			rawTmpl = DefaultMovieTemplate
		} else {
			rawTmpl = DefaultSeriesTemplate
		}
	}

	ext := resolveExt(vars.FileName, vars.Ext)
	origFile := SanitizeSegment(filepath.Base(strings.TrimSpace(vars.FileName)))
	if origFile == "" || origFile == "_" {
		origFile = buildFallbackFileName(vars, ext)
	} else if filepath.Ext(origFile) == "" {
		origFile = origFile + "." + ext
	}

	title := SanitizeSegment(vars.Title)
	if title == "" {
		title = "未命名作品"
	}
	origTitle := SanitizeSegment(vars.OriginalTitle)
	if origTitle == "" {
		origTitle = title
	}
	yearStr := ""
	if vars.Year > 0 {
		yearStr = strconv.Itoa(vars.Year)
	}
	seasonNum := vars.Season
	if seasonNum < 0 {
		seasonNum = 0
	}

	values := map[string]string{
		"initial":       TitleInitial(vars.Title),
		"source":        SanitizeSegment(vars.Source),
		"title":         title,
		"originalTitle": origTitle,
		"year":          yearStr,
		"season":        strconv.Itoa(seasonNum),
		"season00":      fmt.Sprintf("%02d", seasonNum),
		"episode":       formatEpisodeNumber(vars.Episode, false),
		"episode00":     formatEpisodeNumber(vars.Episode, true),
		"episodeTitle":  SanitizeSegment(vars.EpisodeTitle),
		"resolution":    SanitizeSegment(vars.Resolution),
		"videoRange":    SanitizeSegment(vars.VideoRange),
		"filename":      origFile,
		"ext":           ext,
	}

	// 统一将模板内的反斜杠视作目录分隔符，逐段替换变量并清洗每段非法字符
	normalizedTmpl := strings.ReplaceAll(rawTmpl, "\\", "/")
	rawParts := strings.Split(normalizedTmpl, "/")
	cleanParts := make([]string, 0, len(rawParts))

	for _, part := range rawParts {
		rendered := placeholderRe.ReplaceAllStringFunc(part, func(match string) string {
			sub := placeholderRe.FindStringSubmatch(match)
			if len(sub) < 2 {
				return ""
			}
			if val, ok := values[sub[1]]; ok {
				return val
			}
			return ""
		})
		rendered = emptyParensRe.ReplaceAllString(rendered, "")
		rendered = SanitizeSegment(rendered)
		if rendered == "" || rendered == "." || rendered == ".." {
			continue
		}
		cleanParts = append(cleanParts, rendered)
	}

	if len(cleanParts) == 0 {
		cleanParts = []string{origFile}
	}

	// 确保最终文件名带有视频扩展名
	lastIdx := len(cleanParts) - 1
	if filepath.Ext(cleanParts[lastIdx]) == "" {
		cleanParts[lastIdx] = cleanParts[lastIdx] + "." + ext
	}

	joined := filepath.Join(append([]string{absRoot}, cleanParts...)...)
	absTarget, err := filepath.Abs(joined)
	if err != nil {
		return "", fmt.Errorf("解析目标保存路径失败：%w", err)
	}

	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("目标保存路径超出下载根目录范围")
	}

	return absTarget, nil
}
