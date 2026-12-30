package danmaku

import (
	"encoding/xml"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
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

// Options 控制 Canvas 弹幕的样式与过滤规则。
type Options struct {
	FontSize      int
	Opacity       int     // 20..100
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

// FilterComments 按屏蔽类型与屏蔽词规则过滤弹幕，供前端 Canvas 渲染。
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
