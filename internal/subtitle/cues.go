package subtitle

import (
	"errors"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wushuo894/ani-kino/internal/model"
	"golang.org/x/text/encoding/unicode"
)

var (
	cueBreak = regexp.MustCompile(`(?i)<br\s*/?>`)
	cueTag   = regexp.MustCompile(`<[^<>\n]+>|\{\\[^{}]+\}`)
)

// ParseTextCues 将 SRT / WebVTT 转为播放器可按视频时间渲染的纯文本区间。
func ParseTextCues(raw []byte) ([]model.PlayerSubtitleCue, error) {
	if len(raw) >= 2 && ((raw[0] == 0xff && raw[1] == 0xfe) || (raw[0] == 0xfe && raw[1] == 0xff)) {
		var err error
		raw, err = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(raw)
		if err != nil {
			return nil, errors.New("无法读取 UTF-16 字幕")
		}
	}
	if !utf8.Valid(raw) {
		return nil, errors.New("请将外挂字幕保存为 UTF-8 或带 BOM 的 UTF-16")
	}
	normalized := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.TrimPrefix(string(raw), "\ufeff"))
	lines := strings.Split(normalized, "\n")
	var cues []model.PlayerSubtitleCue
	for i := 0; i < len(lines); {
		end := i
		for end < len(lines) && strings.TrimSpace(lines[end]) != "" {
			end++
		}
		if end > i {
			if cue, ok := readCueBlock(lines[i:end]); ok {
				cues = append(cues, cue)
			}
		}
		i = end + 1
	}
	if len(cues) == 0 {
		return nil, errors.New("字幕没有可显示的 SRT 或 WebVTT 时间段")
	}
	sortSubtitleCues(cues)
	return cues, nil
}

// sortSubtitleCues 统一外部字幕的起始时间顺序。
func sortSubtitleCues(cues []model.PlayerSubtitleCue) {
	sort.SliceStable(cues, func(i, j int) bool { return cues[i].StartSec < cues[j].StartSec })
}
// readCueBlock 支持有可选序号或标识符的字幕块，并忽略 VTT 的样式和注释。
func readCueBlock(block []string) (model.PlayerSubtitleCue, bool) {
	first := strings.TrimSpace(block[0])
	if first == "NOTE" || strings.HasPrefix(first, "NOTE ") || strings.HasPrefix(first, "NOTE\t") || first == "STYLE" || first == "REGION" {
		return model.PlayerSubtitleCue{}, false
	}
	for i := 0; i < min(2, len(block)-1); i++ {
		line := strings.TrimSpace(block[i])
		timing := reSRTTimeLine.FindString(line)
		if timing == "" {
			timing = reVTTTimeLine.FindString(line)
		}
		if timing == "" {
			continue
		}
		start, end, _ := strings.Cut(timing, "-->")
		fromSec, toSec := cueSeconds(start), cueSeconds(end)
		text := cueBreak.ReplaceAllString(strings.Join(block[i+1:], "\n"), "\n")
		text = strings.TrimSpace(html.UnescapeString(cueTag.ReplaceAllString(text, "")))
		if fromSec < toSec && text != "" {
			return model.PlayerSubtitleCue{StartSec: fromSec, EndSec: toSec, Text: text}, true
		}
	}
	return model.PlayerSubtitleCue{}, false
}

// cueSeconds 只接收已匹配 SRT / VTT 时间戳格式的字段。
func cueSeconds(raw string) float64 {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	seconds := 0.0
	for _, part := range parts {
		value, _ := strconv.ParseFloat(strings.ReplaceAll(part, ",", "."), 64)
		seconds = seconds*60 + value
	}
	return seconds
}
