package danmaku

import (
	"encoding/xml"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Comment 表示单条弹幕（兼容 B站 / 弹弹Play XML）。
type Comment struct {
	TimeSec float64
	Mode    int // 1: 滚动, 4: 底部, 5: 顶部
	Color   int // RGB 整型颜色
	Text    string
}

type xmlRoot struct {
	Items []struct {
		P    string `xml:"p,attr"`
		Text string `xml:",chardata"`
	} `xml:"d"`
}

// Options 控制生成的 ASS 弹幕样式、过滤规则与时间偏移。
type Options struct {
	FontName      string
	FontSize      int
	Opacity       int     // 20..100
	OffsetSec     float64 // 时间轴偏移秒数（正数推迟，负数提前）
	AreaPct       int     // 显示区域百分比（25/50/75/100，默认 50 不挡字幕）
	Speed         float64 // 滚动速度倍率（0.5..2.0，默认 1.0）
	BlockTop      bool    // 屏蔽顶部弹幕
	BlockBottom   bool    // 屏蔽底部弹幕
	BlockScroll   bool    // 屏蔽滚动弹幕
	BlockKeywords string  // 屏蔽词（每行一个，/pattern/ 视为正则）
}

// ParseXMLFile 解析本地 B站 / 弹弹Play XML 弹幕文件。
func ParseXMLFile(xmlPath string) ([]Comment, error) {
	raw, err := os.ReadFile(xmlPath)
	if err != nil {
		return nil, err
	}
	var root xmlRoot
	if err := xml.Unmarshal(raw, &root); err != nil {
		return nil, err
	}

	out := make([]Comment, 0, len(root.Items))
	for _, it := range root.Items {
		text := strings.TrimSpace(it.Text)
		if text == "" || it.P == "" {
			continue
		}
		parts := strings.Split(it.P, ",")
		if len(parts) < 4 {
			continue
		}
		sec, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		if err != nil || sec < 0 {
			continue
		}
		mode, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
		if mode != 1 && mode != 4 && mode != 5 {
			mode = 1
		}
		color, _ := strconv.Atoi(strings.TrimSpace(parts[3]))
		if color <= 0 {
			color = 0xFFFFFF
		}
		out = append(out, Comment{
			TimeSec: sec,
			Mode:    mode,
			Color:   color,
			Text:    text,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].TimeSec < out[j].TimeSec
	})
	return out, nil
}

// ConvertXMLToASSFile 将本地 XML 弹幕转换为标准 1920x1080 ASS 文件供 libmpv/libass 原生渲染。
func ConvertXMLToASSFile(xmlPath, outputDir string, opts Options) (string, int, error) {
	comments, err := ParseXMLFile(xmlPath)
	if err != nil {
		return "", 0, err
	}
	if len(comments) == 0 {
		return "", 0, nil
	}
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return "", 0, err
	}
	content := BuildASS(comments, opts)
	base := strings.TrimSuffix(filepath.Base(xmlPath), filepath.Ext(xmlPath))
	outPath := filepath.Join(outputDir, base+".danmaku.ass")
	if err := os.WriteFile(outPath, []byte(content), 0o600); err != nil {
		return "", 0, err
	}
	return outPath, len(comments), nil
}

// FilterComments 按屏蔽类型与屏蔽词规则过滤弹幕，供前端 Canvas 渲染或 ASS 生成复用。
func FilterComments(comments []Comment, opts Options) []Comment {
	if len(comments) == 0 {
		return nil
	}
	matcher := compileKeywordFilter(opts.BlockKeywords)
	out := make([]Comment, 0, len(comments))
	for _, c := range comments {
		if (c.Mode == 5 && opts.BlockTop) ||
			(c.Mode == 4 && opts.BlockBottom) ||
			(c.Mode != 4 && c.Mode != 5 && opts.BlockScroll) {
			continue
		}
		if matcher != nil && matcher(c.Text) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// BuildASS 生成带防重叠轨道调度的 ASS 字幕脚本。
func BuildASS(comments []Comment, opts Options) string {
	fontName := opts.FontName
	if fontName == "" {
		fontName = "Noto Sans CJK SC"
	}
	fontSize := opts.FontSize
	if fontSize < 24 || fontSize > 64 {
		fontSize = 38
	}
	opacity := opts.Opacity
	if opacity < 20 || opacity > 100 {
		opacity = 80
	}
	// ASS Alpha：00 为完全不透明，FF 为完全透明
	alpha := int(math.Round(float64(100-opacity) * 255.0 / 100.0))
	alphaHex := fmt.Sprintf("%02X", alpha)

	const (
		playResX   = 1920
		playResY   = 1080
		fixedDur   = 4.5
		topPadding = 24
	)
	speed := opts.Speed
	if speed < 0.5 || speed > 2.0 {
		speed = 1.0
	}
	scrollDur := 10.0 / speed

	areaPct := opts.AreaPct
	if areaPct < 25 || areaPct > 100 {
		areaPct = 50
	}
	lineHeight := fontSize + 10
	usableH := (playResY - topPadding - 40) * areaPct / 100
	maxTracks := usableH / lineHeight
	if maxTracks < 3 {
		maxTracks = 3
	}
	if maxTracks > 18 {
		maxTracks = 18
	}
	scrollTracks := make([]float64, maxTracks)
	topTracks := make([]float64, 6)
	bottomTracks := make([]float64, 6)

	matcher := compileKeywordFilter(opts.BlockKeywords)

	var sb strings.Builder
	sb.WriteString("[Script Info]\n")
	sb.WriteString("Title: AniKino Danmaku\n")
	sb.WriteString("ScriptType: v4.00+\n")
	sb.WriteString(fmt.Sprintf("PlayResX: %d\nPlayResY: %d\n", playResX, playResY))
	sb.WriteString("ScaledBorderAndShadow: yes\n\n")
	sb.WriteString("[V4+ Styles]\n")
	sb.WriteString("Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n")
	sb.WriteString(fmt.Sprintf("Style: Danmaku,%s,%d,&H%sFFFFFF,&H%sFFFFFF,&H%s000000,&H%s000000,1,0,0,0,100,100,0,0,1,2,0,7,0,0,0,1\n\n",
		fontName, fontSize, alphaHex, alphaHex, alphaHex, alphaHex))
	sb.WriteString("[Events]\n")
	sb.WriteString("Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")

	for _, c := range comments {
		startSec := c.TimeSec + opts.OffsetSec
		if startSec < 0 {
			continue
		}
		if (c.Mode == 5 && opts.BlockTop) || (c.Mode == 4 && opts.BlockBottom) || (c.Mode != 4 && c.Mode != 5 && opts.BlockScroll) {
			continue
		}
		if matcher != nil && matcher(c.Text) {
			continue
		}
		text := escapeASS(c.Text)
		colorTag := assColorTag(c.Color)
		switch c.Mode {
		case 5: // 顶部弹幕
			row := pickTrack(topTracks, startSec)
			topTracks[row] = startSec + fixedDur
			y := topPadding + row*lineHeight
			sb.WriteString(fmt.Sprintf("Dialogue: 3,%s,%s,Danmaku,,0,0,0,,{\\an8\\pos(%d,%d)%s}%s\n",
				formatASSTime(startSec), formatASSTime(startSec+fixedDur), playResX/2, y, colorTag, text))
		case 4: // 底部弹幕
			row := pickTrack(bottomTracks, startSec)
			bottomTracks[row] = startSec + fixedDur
			y := playResY - 70 - row*lineHeight
			sb.WriteString(fmt.Sprintf("Dialogue: 3,%s,%s,Danmaku,,0,0,0,,{\\an2\\pos(%d,%d)%s}%s\n",
				formatASSTime(startSec), formatASSTime(startSec+fixedDur), playResX/2, y, colorTag, text))
		default: // 滚动弹幕
			row := pickTrack(scrollTracks, startSec)
			estWidth := utf8.RuneCountInString(c.Text) * fontSize
			if estWidth < fontSize*2 {
				estWidth = fontSize * 2
			}
			// 估算该轨道文字完全离开右边缘所需时间，避免前后重叠
			clearTime := scrollDur * float64(estWidth+60) / float64(playResX+estWidth)
			scrollTracks[row] = startSec + clearTime
			y := topPadding + row*lineHeight
			sb.WriteString(fmt.Sprintf("Dialogue: 2,%s,%s,Danmaku,,0,0,0,,{\\move(%d,%d,%d,%d)%s}%s\n",
				formatASSTime(startSec), formatASSTime(startSec+scrollDur),
				playResX+20, y, -estWidth-20, y, colorTag, text))
		}
	}
	return sb.String()
}

func pickTrack(tracks []float64, now float64) int {
	bestIdx := 0
	bestFreeAt := tracks[0]
	for i, freeAt := range tracks {
		if freeAt <= now {
			return i
		}
		if freeAt < bestFreeAt {
			bestFreeAt = freeAt
			bestIdx = i
		}
	}
	return bestIdx
}

func assColorTag(rgb int) string {
	if rgb == 0xFFFFFF {
		return ""
	}
	r := (rgb >> 16) & 0xFF
	g := (rgb >> 8) & 0xFF
	b := rgb & 0xFF
	// ASS 颜色为 BGR 顺序
	return fmt.Sprintf("\\c&H%02X%02X%02X&", b, g, r)
}

func formatASSTime(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	totalCS := int(math.Round(sec * 100))
	cs := totalCS % 100
	totalSec := totalCS / 100
	s := totalSec % 60
	m := (totalSec / 60) % 60
	h := totalSec / 3600
	return fmt.Sprintf("%d:%02d:%02d.%02d", h, m, s, cs)
}

func escapeASS(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `{`, `\{`)
	s = strings.ReplaceAll(s, `}`, `\}`)
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", `\N`)
	return s
}

func compileKeywordFilter(raw string) func(string) bool {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var plains []string
	var regexps []*regexp.Regexp
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		if len(s) >= 2 && strings.HasPrefix(s, "/") && strings.HasSuffix(s, "/") {
			if re, err := regexp.Compile("(?i)" + s[1:len(s)-1]); err == nil {
				regexps = append(regexps, re)
				continue
			}
		}
		plains = append(plains, strings.ToLower(s))
	}
	if len(plains) == 0 && len(regexps) == 0 {
		return nil
	}
	return func(text string) bool {
		low := strings.ToLower(text)
		for _, kw := range plains {
			if strings.Contains(low, kw) {
				return true
			}
		}
		for _, re := range regexps {
			if re.MatchString(text) {
				return true
			}
		}
		return false
	}
}
