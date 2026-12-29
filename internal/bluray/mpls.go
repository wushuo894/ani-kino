package bluray

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ReadWindow 映射单个 PlayItem 的解码预卷和正片时间区间。
type ReadWindow struct {
	Clip       int
	In, Out    float64
	InputStart float64
	Preroll    float64
}

// ReadWindows 从目标所在片段开始，留出最多三秒的解码预卷，以便保留裁剪点依赖的关键帧。
func (p Playlist) ReadWindows(start float64) []ReadWindow {
	var position, input float64
	var windows []ReadWindow
	for index, item := range p.Items {
		length := float64(item.OutTime-item.InTime) / 45000
		if position+length > start {
			in := float64(item.InTime)/45000 + max(0, start-position)
			before := max(0, in-3)
			out := float64(item.OutTime) / 45000
			windows = append(windows, ReadWindow{index, before, out, input, in - before})
			input += out - before
		}
		position += length
	}
	return windows
}

// ConcatManifest 声明各片段的读取区间，包含用于解码但不用于呈现的预卷。
func ConcatManifest(windows []ReadWindow, clipURL func(index int) string) string {
	var out strings.Builder
	out.WriteString("ffconcat version 1.0\n")
	for _, window := range windows {
		fmt.Fprintf(&out, "file '%s'\ninpoint %.6f\noutpoint %.6f\nduration %.6f\n",
			strings.ReplaceAll(clipURL(window.Clip), "'", "'\\''"), window.In,
			window.Out, window.Out-window.In)
	}
	return out.String()
}

// PlayItem 描述蓝光 MPLS 播放列表中的单个 .m2ts 片段。
type PlayItem struct {
	ClipName    string  // 5 位剪辑编号，如 "00001"（对应 BDMV/STREAM/00001.m2ts）
	CodecID     string  // 通常为 "M2TS"
	InTime      uint32  // 45kHz 起始时间戳
	OutTime     uint32  // 45kHz 结束时间戳
	DurationSec float64 // 该片段时长（秒）
}

// Playlist 描述解析后的单个蓝光 .mpls 播放列表。
type Playlist struct {
	Name         string
	Items        []PlayItem
	DurationSec  float64
	ChapterTimes []float64
}

// ParseMPLS 解析蓝光 BDMV/PLAYLIST/*.mpls 二进制数据，提取 PlayItem 序列与总时长。
func ParseMPLS(name string, data []byte) (Playlist, error) {
	if len(data) < 40 {
		return Playlist{}, errors.New("MPLS 文件过短")
	}
	if string(data[0:4]) != "MPLS" {
		return Playlist{}, fmt.Errorf("无效的 MPLS 文件头: %q", string(data[0:4]))
	}
	playlistStart := int(binary.BigEndian.Uint32(data[8:12]))
	if playlistStart < 40 || playlistStart+10 > len(data) {
		return Playlist{}, errors.New("MPLS PlayList 偏移越界")
	}

	numPlayItems := int(binary.BigEndian.Uint16(data[playlistStart+6 : playlistStart+8]))
	pos := playlistStart + 10
	items := make([]PlayItem, 0, numPlayItems)
	var totalSec float64

	for i := 0; i < numPlayItems; i++ {
		if pos+2 > len(data) {
			break
		}
		itemLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		bodyStart := pos + 2
		bodyEnd := bodyStart + itemLen
		if bodyEnd > len(data) || itemLen < 20 {
			break
		}
		clipName := strings.TrimSpace(string(data[bodyStart : bodyStart+5]))
		codecID := strings.TrimSpace(string(data[bodyStart+5 : bodyStart+9]))
		inTime := binary.BigEndian.Uint32(data[bodyStart+12 : bodyStart+16])
		outTime := binary.BigEndian.Uint32(data[bodyStart+16 : bodyStart+20])

		var dur float64
		if outTime > inTime {
			dur = float64(outTime-inTime) / 45000.0
		}
		if clipName != "" {
			items = append(items, PlayItem{
				ClipName:    clipName,
				CodecID:     codecID,
				InTime:      inTime,
				OutTime:     outTime,
				DurationSec: dur,
			})
			totalSec += dur
		}
		pos = bodyEnd
	}

	if len(items) == 0 {
		return Playlist{}, errors.New("MPLS 未包含有效 PlayItem")
	}
	return Playlist{
		Name:         name,
		Items:        items,
		DurationSec:  totalSec,
		ChapterTimes: parsePlaylistChapters(data, items),
	}, nil
}

// parsePlaylistChapters 将入口标记从剪辑的 45kHz 时钟换算为主播放列表的秒数。
func parsePlaylistChapters(data []byte, items []PlayItem) []float64 {
	start := int(binary.BigEndian.Uint32(data[12:16]))
	if start < 40 || start > len(data)-6 {
		return nil
	}
	size := int(binary.BigEndian.Uint32(data[start : start+4]))
	if size < 2 || size > len(data)-start-4 {
		return nil
	}
	count := int(binary.BigEndian.Uint16(data[start+4 : start+6]))
	if count > (size-2)/14 {
		return nil
	}
	offsets := make([]float64, len(items))
	for i := 1; i < len(items); i++ {
		offsets[i] = offsets[i-1] + items[i-1].DurationSec
	}
	var chapters []float64
	for i := 0; i < count; i++ {
		mark := data[start+6+i*14:][:14]
		index := int(binary.BigEndian.Uint16(mark[2:4]))
		if mark[1] != 1 || index >= len(items) {
			continue
		}
		item := items[index]
		pts := binary.BigEndian.Uint32(mark[4:8])
		if pts >= item.InTime && pts < item.OutTime {
			chapters = append(chapters, offsets[index]+float64(pts-item.InTime)/45000)
		}
	}
	slices.Sort(chapters)
	return slices.Compact(chapters)
}

// SelectMainPlaylist 从多个 MPLS 播放列表中挑出最可能为主正片的一条（总有效时长最长，规避纯循环重复短片）。
func SelectMainPlaylist(list []Playlist) (Playlist, bool) {
	var best Playlist
	bestScore := -1.0
	for _, pl := range list {
		if len(pl.Items) == 0 {
			continue
		}
		// 计算去重后的有效时长，避免某些蓝光菜单循环播放短片段导致总时长虚高
		seen := make(map[string]bool, len(pl.Items))
		var uniqueDur float64
		for _, it := range pl.Items {
			key := fmt.Sprintf("%s:%d:%d", it.ClipName, it.InTime, it.OutTime)
			if seen[key] {
				continue
			}
			seen[key] = true
			uniqueDur += it.DurationSec
		}
		score := uniqueDur
		if score <= 0 {
			score = pl.DurationSec
		}
		if score > bestScore {
			bestScore = score
			best = pl
		}
	}
	if bestScore < 0 {
		return Playlist{}, false
	}
	return best, true
}
