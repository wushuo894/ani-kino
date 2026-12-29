package subtitle

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

type ttmlInterval struct {
	begin, end, next float64
	sequential       bool
}

type ttmlRates struct {
	frame, subFrame, tick float64
}

// IsTTMLFormat 判断常用的 TTML/DFXP 文件扩展名和媒体轨标识。
func IsTTMLFormat(format string) bool {
	switch strings.ToLower(format) {
	case "ttml", "dfxp", "imsc", "stpp":
		return true
	default:
		return false
	}
}

// ParseTTMLCues 读取独立 TTML/DFXP 的文本、换行和媒体时钟时间段。
func ParseTTMLCues(raw []byte) ([]model.PlayerSubtitleCue, error) {
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	const lastTime = 1 << 31
	rates := ttmlRates{frame: 30, subFrame: 1, tick: 1}
	clock := []ttmlInterval{{end: lastTime}}
	var cues []model.PlayerSubtitleCue
	var current *model.PlayerSubtitleCue
	var text strings.Builder
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("无法解析 TTML/DFXP 字幕")
		}
		switch tag := token.(type) {
		case xml.StartElement:
			if len(clock) == 1 {
				if tag.Name.Local != "tt" {
					return nil, errors.New("文件不是 TTML/DFXP 字幕")
				}
				rates = readTTMLRates(tag.Attr)
			}
			interval := readTTMLInterval(clock[len(clock)-1], tag.Attr, rates)
			clock = append(clock, interval)
			switch tag.Name.Local {
			case "p":
				current = &model.PlayerSubtitleCue{StartSec: interval.begin, EndSec: interval.end}
				text.Reset()
			case "br":
				if current != nil {
					text.WriteByte('\n')
				}
			}
		case xml.CharData:
			if current != nil {
				text.WriteString(strings.Map(func(r rune) rune {
					if r == '\r' || r == '\n' || r == '\t' {
						return ' '
					}
					return r
				}, string(tag)))
			}
		case xml.EndElement:
			ended := clock[len(clock)-1]
			clock = clock[:len(clock)-1]
			if parent := &clock[len(clock)-1]; parent.sequential {
				parent.next = ended.end
			}
			if tag.Name.Local == "p" && current != nil {
				// XML 源中的缩进不是字幕换行，只有 br 元素显式换行。
				current.Text = strings.TrimSpace(text.String())
				if current.Text != "" && current.StartSec < current.EndSec {
					cues = append(cues, *current)
				}
				current = nil
			}
		}
	}
	if len(cues) == 0 {
		return nil, errors.New("TTML/DFXP 没有可显示的文本字幕")
	}
	sortSubtitleCues(cues)
	for i := 0; i+1 < len(cues); i++ {
		if cues[i].EndSec == lastTime && cues[i+1].StartSec > cues[i].StartSec {
			cues[i].EndSec = cues[i+1].StartSec
		}
	}
	return cues, nil
}

// readTTMLRates 解析 TTML 帧数及 tick 时间表达式对应的速率。
func readTTMLRates(attrs []xml.Attr) ttmlRates {
	rates := ttmlRates{frame: 30, subFrame: 1, tick: 1}
	multiplier := 1.0
	for _, attr := range attrs {
		value, _ := strconv.ParseFloat(attr.Value, 64)
		switch attr.Name.Local {
		case "frameRate":
			if value > 0 && !math.IsInf(value, 0) {
				rates.frame = value
			}
		case "subFrameRate":
			if value > 0 && !math.IsInf(value, 0) {
				rates.subFrame = value
			}
		case "tickRate":
			if value > 0 && !math.IsInf(value, 0) {
				rates.tick = value
			}
		case "frameRateMultiplier":
			fields := strings.Fields(attr.Value)
			if len(fields) == 2 {
				n, _ := strconv.ParseFloat(fields[0], 64)
				d, _ := strconv.ParseFloat(fields[1], 64)
				if n > 0 && d > 0 && !math.IsInf(n, 0) && !math.IsInf(d, 0) {
					multiplier = n / d
				}
			}
		}
	}
	rates.frame *= multiplier
	return rates
}

// readTTMLInterval 应用父级时间范围及 par/seq 容器中的相对 begin、end 和 dur。
func readTTMLInterval(parent ttmlInterval, attrs []xml.Attr, rates ttmlRates) ttmlInterval {
	base := parent.begin
	if parent.sequential {
		base = parent.next
	}
	interval := ttmlInterval{begin: base, end: parent.end}
	duration := -1.0
	for _, attr := range attrs {
		value, valid := ttmlSeconds(attr.Value, rates)
		switch attr.Name.Local {
		case "begin":
			if valid {
				interval.begin = base + value
			}
		case "end":
			if valid {
				interval.end = min(parent.end, base+value)
			}
		case "dur":
			if valid {
				duration = value
			}
		case "timeContainer":
			interval.sequential = attr.Value == "seq"
		}
	}
	if duration >= 0 {
		interval.end = min(interval.end, interval.begin+duration)
	}
	interval.next = interval.begin
	return interval
}

// ttmlSeconds 同时接受时钟、帧时钟和带单位的偏移时间。
func ttmlSeconds(value string, rates ttmlRates) (float64, bool) {
	value = strings.TrimSpace(value)
	parts := strings.Split(value, ":")
	if len(parts) == 3 || len(parts) == 4 {
		seconds := 0.0
		for i, part := range parts {
			v, err := strconv.ParseFloat(part, 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				return 0, false
			}
			if i == 3 {
				frameText, subText, _ := strings.Cut(part, ".")
				frame, _ := strconv.Atoi(frameText)
				sub, _ := strconv.Atoi(subText)
				seconds += (float64(frame) + float64(sub)/rates.subFrame) / rates.frame
			} else {
				seconds = seconds*60 + v
			}
		}
		return seconds, true
	}
	for _, unit := range []struct {
		suffix string
		scale  float64
	}{{"ms", 0.001}, {"h", 3600}, {"m", 60}, {"s", 1}, {"f", 1 / rates.frame}, {"t", 1 / rates.tick}} {
		if number, found := strings.CutSuffix(value, unit.suffix); found {
			v, err := strconv.ParseFloat(number, 64)
			result := v * unit.scale
			return result, err == nil && result >= 0 && !math.IsInf(result, 0)
		}
	}
	return 0, false
}

// TTMLToSRT 提供给无法直接打开独立 TTML 文件的 libmpv 字幕入口。
func TTMLToSRT(raw []byte) ([]byte, error) {
	cues, err := ParseTTMLCues(raw)
	if err != nil {
		return nil, err
	}
	var result strings.Builder
	for i, cue := range cues {
		fmt.Fprintf(&result, "%d\n%s --> %s\n%s\n\n", i+1, srtClock(cue.StartSec), srtClock(cue.EndSec), cue.Text)
	}
	return []byte(result.String()), nil
}

// srtClock 以整数毫秒输出 SRT 时间戳，避免浮点小数导致的跨秒错误。
func srtClock(seconds float64) string {
	ms := int64(math.Round(seconds * 1000))
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}
