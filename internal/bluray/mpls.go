package bluray

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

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
	Name        string
	Items       []PlayItem
	DurationSec float64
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
		Name:        name,
		Items:       items,
		DurationSec: totalSec,
	}, nil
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
