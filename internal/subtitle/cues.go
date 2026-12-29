package subtitle

import (
	"errors"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wushuo894/ani-kino/internal/model"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	encunicode "golang.org/x/text/encoding/unicode"
)

var (
	cueBreak = regexp.MustCompile(`(?i)<br\s*/?>`)
	cueTag   = regexp.MustCompile(`<[^<>\n]+>|\{\\[^{}]+\}`)
)

// DecodeSubtitleBytes 将常见字幕编码（UTF-8、带 BOM 的 UTF-16、GB18030/GBK、Big5、Shift-JIS）统一解码为无 BOM 的 UTF-8。
func DecodeSubtitleBytes(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	if len(raw) >= 2 && ((raw[0] == 0xff && raw[1] == 0xfe) || (raw[0] == 0xfe && raw[1] == 0xff)) {
		decoded, err := encunicode.UTF16(encunicode.LittleEndian, encunicode.ExpectBOM).NewDecoder().Bytes(raw)
		if err != nil {
			return nil, errors.New("无法读取 UTF-16 字幕")
		}
		return []byte(strings.TrimPrefix(string(decoded), "\ufeff")), nil
	}
	if utf8.Valid(raw) {
		return []byte(strings.TrimPrefix(string(raw), "\ufeff")), nil
	}
	candidates := []struct {
		enc   encoding.Encoding
		bonus int
	}{
		{simplifiedchinese.GB18030, 12}, // 简体老番最常见，同分优先
		{traditionalchinese.Big5, 6},
		{japanese.ShiftJIS, 4},
	}
	var best []byte
	bestScore := -1 << 30
	for _, c := range candidates {
		out, err := c.enc.NewDecoder().Bytes(raw)
		if err != nil || !utf8.Valid(out) {
			continue
		}
		sc := scoreDecodedSubtitleText(string(out)) + c.bonus
		if sc > bestScore {
			bestScore = sc
			best = out
		}
	}
	if len(best) == 0 || bestScore <= 0 {
		return nil, errors.New("无法识别外挂字幕编码，请将其转换为 UTF-8 后重试")
	}
	return []byte(strings.TrimPrefix(string(best), "\ufeff")), nil
}

// scoreDecodedSubtitleText 评估解码后的字幕文本可读性：合法汉字/假名/ASCII 标点加分，替换符与异常控制字符重扣分。
func scoreDecodedSubtitleText(s string) int {
	score := 0
	for _, r := range s {
		switch {
		case r == utf8.RuneError:
			score -= 80
		case r == '\n' || r == '\r' || r == '\t':
			score += 1
		case r < 0x20 || (r >= 0x7f && r < 0xa0):
			score -= 30
		case r <= 0x7e:
			score += 1
		case unicode.In(r, unicode.Han):
			score += 4
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			score += 5
		case unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r):
			score += 2
		default:
			score -= 4
		}
	}
	return score
}

// ParseTextCues 将 SRT / WebVTT 转为播放器可按视频时间渲染的纯文本区间。
func ParseTextCues(raw []byte) ([]model.PlayerSubtitleCue, error) {
	decoded, err := DecodeSubtitleBytes(raw)
	if err != nil {
		return nil, err
	}
	normalized := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(decoded))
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
