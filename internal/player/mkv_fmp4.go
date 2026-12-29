package player

import (
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type fmp4VideoTrack struct {
	trackID         uint32
	movieTimescale  uint32
	trackTimescale  uint32
	emptyEditTicks  uint64
	mediaTimeOffset int64
}

// parseFMP4FirstVideoPTS 直接解析 init(.mp4|-vid.mp4) 与首个视频分片的 ISO BMFF 盒子获取首视频包 PTS，
// 避免每次 MKV 流式起播都额外冷启动一次 ffprobe 子进程（可省 150~400ms）。
func parseFMP4FirstVideoPTS(dir string) (float64, bool) {
	initName, fragName := "init.mp4", "part-000000.m4s"
	initData, err := os.ReadFile(filepath.Join(dir, initName))
	if err != nil {
		initName, fragName = "init-vid.mp4", "part-vid-000000.m4s"
		initData, err = os.ReadFile(filepath.Join(dir, initName))
		if err != nil {
			return 0, false
		}
	}
	track, ok := parseFMP4VideoTrack(initData)
	if !ok || track.trackTimescale == 0 {
		return 0, false
	}
	fragData, err := os.ReadFile(filepath.Join(dir, fragName))
	if err != nil {
		return 0, false
	}
	dts, cto, _, ok := parseFMP4FirstSampleTiming(fragData, track.trackID)
	if !ok {
		return 0, false
	}
	var delaySec float64
	if track.emptyEditTicks > 0 {
		if track.movieTimescale == 0 {
			return 0, false
		}
		delaySec = float64(track.emptyEditTicks) / float64(track.movieTimescale)
	}
	pts := delaySec + (float64(dts)+float64(cto)-float64(track.mediaTimeOffset))/float64(track.trackTimescale)
	if math.IsNaN(pts) || math.IsInf(pts, 0) || pts < 0 {
		return 0, false
	}
	return pts, true
}

// readMP4BoxHeader 解析普通长度、扩展长度和延伸到父盒末尾的 MP4 盒。
func readMP4BoxHeader(data []byte) (kind string, size, header int, ok bool) {
	if len(data) < 8 {
		return "", 0, 0, false
	}
	length := uint64(binary.BigEndian.Uint32(data[:4]))
	header = 8
	switch length {
	case 0:
		length = uint64(len(data))
	case 1:
		if len(data) < 16 {
			return "", 0, 0, false
		}
		length, header = binary.BigEndian.Uint64(data[8:16]), 16
	}
	if length < uint64(header) || length > uint64(len(data)) {
		return "", 0, 0, false
	}
	return string(data[4:8]), int(length), header, true
}

// iterMP4Boxes 按顺序读取盒载荷，遇到无效边界或回调要求停止时结束。
func iterMP4Boxes(data []byte, fn func(boxType string, payload []byte) bool) {
	for offset := 0; offset < len(data); {
		boxType, size, header, ok := readMP4BoxHeader(data[offset:])
		if !ok {
			return
		}
		payload := data[offset+header : offset+size]
		if !fn(boxType, payload) {
			return
		}
		offset += size
	}
}

// codedVideoBitDepth 读取编码配置中的亮度位深，不使用 MP4 样本条目的 RGB 深度字段。
func codedVideoBitDepth(box string, data []byte) int {
	switch box {
	case "hvcC":
		if len(data) >= 23 && data[0] == 1 {
			return 8 + int(data[17]&7)
		}
	case "av1C":
		if len(data) >= 4 && data[0] == 0x81 {
			switch {
			case data[2]&0x60 == 0x60:
				return 12
			case data[2]&0x40 != 0:
				return 10
			default:
				return 8
			}
		}
	case "avcC":
		if _, ok := parseAVCCPixelFormat(data); ok {
			return 8
		}
	}
	return 0
}

// fmp4HLSVideoColor 读取输出视频样本的色彩信令，供主清单和播放统计使用。
func fmp4HLSVideoColor(initData []byte) (videoRange string, canConvertToSDR bool, colorInfo, videoCodec string, bitDepth int) {
	var walk func([]byte)
	walk = func(data []byte) {
		iterMP4Boxes(data, func(kind string, payload []byte) bool {
			switch kind {
			case "moov", "trak", "mdia", "minf", "stbl":
				walk(payload)
			case "stsd":
				if len(payload) >= 8 {
					walk(payload[8:])
				}
			case "hvc1", "hev1", "dvh1", "dvhe", "av01", "avc1", "avc3":
				// VisualSampleEntry 在子盒之前有固定 78 字节。
				if len(payload) < 78 {
					break
				}
				transfer, dolby := uint16(0), kind == "dvh1" || kind == "dvhe"
				videoCodec = kind
				var primaries uint16
				iterMP4Boxes(payload[78:], func(child string, value []byte) bool {
					switch child {
					case "colr":
						if len(value) >= 10 && (string(value[:4]) == "nclx" || string(value[:4]) == "nclc") {
							primaries = binary.BigEndian.Uint16(value[4:6])
							transfer = binary.BigEndian.Uint16(value[6:8])
						}
					case "dvcC", "dvvC", "dvwC":
						dolby = true
					case "hvcC", "av1C", "avcC":
						bitDepth = codedVideoBitDepth(child, value)
					}
					return true
				})
				switch {
				case transfer == 18:
					videoRange = "HLG"
				case transfer == 16 || dolby:
					videoRange = "PQ"
				default:
					videoRange = "SDR"
				}
				canConvertToSDR = videoRange != "SDR" && !dolby && (kind == "hvc1" || kind == "hev1")
				var labels []string
				if dolby {
					labels = append(labels, "Dolby Vision")
				}
				switch primaries {
				case 1:
					labels = append(labels, "BT.709")
				case 9:
					labels = append(labels, "BT.2020")
				case 12:
					labels = append(labels, "Display P3")
				}
				switch transfer {
				case 1, 6, 13, 14, 15:
					if !dolby {
						labels = append(labels, "SDR")
					}
				case 16, 18:
					labels = append(labels, videoRange)
				}
				colorInfo = strings.Join(labels, " · ")
			}
			return videoRange == ""
		})
	}
	walk(initData)
	return videoRange, canConvertToSDR, colorInfo, videoCodec, bitDepth
}

func parseFMP4VideoTrack(initData []byte) (info fmp4VideoTrack, ok bool) {
	iterMP4Boxes(initData, func(boxType string, payload []byte) bool {
		if boxType != "moov" {
			return true
		}
		var movieTimescale uint32
		iterMP4Boxes(payload, func(childType string, childPayload []byte) bool {
			if childType == "mvhd" && len(childPayload) >= 4 {
				version := childPayload[0]
				if version == 0 && len(childPayload) >= 16 {
					movieTimescale = binary.BigEndian.Uint32(childPayload[12:16])
				} else if version == 1 && len(childPayload) >= 24 {
					movieTimescale = binary.BigEndian.Uint32(childPayload[20:24])
				}
			}
			return true
		})

		iterMP4Boxes(payload, func(childType string, childPayload []byte) bool {
			if childType != "trak" {
				return true
			}
			var id, scale uint32
			var isVideo bool
			var emptyTicks uint64
			var mediaOffset int64
			iterMP4Boxes(childPayload, func(t string, p []byte) bool {
				switch t {
				case "tkhd":
					if len(p) >= 4 {
						version := p[0]
						if version == 0 && len(p) >= 16 {
							id = binary.BigEndian.Uint32(p[12:16])
						} else if version == 1 && len(p) >= 24 {
							id = binary.BigEndian.Uint32(p[20:24])
						}
					}
				case "edts":
					iterMP4Boxes(p, func(et string, ep []byte) bool {
						if et == "elst" {
							emptyTicks, mediaOffset = parseFMP4EditList(ep)
							return false
						}
						return true
					})
				case "mdia":
					iterMP4Boxes(p, func(mt string, mp []byte) bool {
						switch mt {
						case "hdlr":
							if len(mp) >= 12 && string(mp[8:12]) == "vide" {
								isVideo = true
							}
						case "mdhd":
							if len(mp) >= 4 {
								version := mp[0]
								if version == 0 && len(mp) >= 16 {
									scale = binary.BigEndian.Uint32(mp[12:16])
								} else if version == 1 && len(mp) >= 24 {
									scale = binary.BigEndian.Uint32(mp[20:24])
								}
							}
						}
						return true
					})
				}
				return true
			})
			if isVideo && id > 0 && scale > 0 {
				info = fmp4VideoTrack{
					trackID:         id,
					movieTimescale:  movieTimescale,
					trackTimescale:  scale,
					emptyEditTicks:  emptyTicks,
					mediaTimeOffset: mediaOffset,
				}
				ok = true
				return false
			}
			return true
		})
		return !ok
	})
	return info, ok
}

// parseFMP4EditList 提取片头 empty edit 延迟与首个有效媒体时间偏移，对齐 FFmpeg 的时间轴计算。
func parseFMP4EditList(data []byte) (emptyTicks uint64, mediaOffset int64) {
	if len(data) < 8 {
		return 0, 0
	}
	version := data[0]
	count := binary.BigEndian.Uint32(data[4:8])
	pos := 8
	for i := uint32(0); i < count; i++ {
		var segDur uint64
		var mediaTime int64
		if version == 0 {
			if pos+12 > len(data) {
				break
			}
			segDur = uint64(binary.BigEndian.Uint32(data[pos : pos+4]))
			mediaTime = int64(int32(binary.BigEndian.Uint32(data[pos+4 : pos+8])))
			pos += 12
		} else if version == 1 {
			if pos+20 > len(data) {
				break
			}
			segDur = binary.BigEndian.Uint64(data[pos : pos+8])
			mediaTime = int64(binary.BigEndian.Uint64(data[pos+8 : pos+16]))
			pos += 20
		} else {
			break
		}
		if mediaTime == -1 {
			emptyTicks += segDur
			continue
		}
		mediaOffset = mediaTime
		break
	}
	return emptyTicks, mediaOffset
}

// parseFMP4FirstSampleTiming 读取首个视频片段的解码时间、显示偏移和样本数。
func parseFMP4FirstSampleTiming(fragData []byte, videoTrackID uint32) (dts uint64, cto int64, samples uint64, ok bool) {
	iterMP4Boxes(fragData, func(boxType string, payload []byte) bool {
		if boxType != "moof" {
			return true
		}
		iterMP4Boxes(payload, func(childType string, childPayload []byte) bool {
			if childType != "traf" {
				return true
			}
			var matched bool
			var hasTFDT bool
			var baseDTS uint64
			var firstCTO int64
			var sampleTotal uint64
			iterMP4Boxes(childPayload, func(t string, p []byte) bool {
				switch t {
				case "tfhd":
					if len(p) >= 8 && binary.BigEndian.Uint32(p[4:8]) == videoTrackID {
						matched = true
					}
				case "tfdt":
					if len(p) >= 4 {
						version := p[0]
						if version == 0 && len(p) >= 8 {
							baseDTS = uint64(binary.BigEndian.Uint32(p[4:8]))
							hasTFDT = true
						} else if version == 1 && len(p) >= 12 {
							baseDTS = binary.BigEndian.Uint64(p[4:12])
							hasTFDT = true
						}
					}
				case "trun":
					if len(p) >= 8 {
						version := p[0]
						flags := uint32(p[1])<<16 | uint32(p[2])<<8 | uint32(p[3])
						sampleCount := binary.BigEndian.Uint32(p[4:8])
						sampleTotal += uint64(sampleCount)
						pos := 8
						if flags&0x000001 != 0 {
							pos += 4 // data_offset
						}
						if flags&0x000004 != 0 {
							pos += 4 // first_sample_flags
						}
						if sampleCount > 0 && flags&0x000800 != 0 {
							if flags&0x000100 != 0 {
								pos += 4 // sample_duration
							}
							if flags&0x000200 != 0 {
								pos += 4 // sample_size
							}
							if flags&0x000400 != 0 {
								pos += 4 // sample_flags
							}
							if pos+4 <= len(p) {
								raw := binary.BigEndian.Uint32(p[pos : pos+4])
								if version == 0 {
									firstCTO = int64(raw)
								} else {
									firstCTO = int64(int32(raw))
								}
							}
						}
					}
				}
				return true
			})
			if matched && hasTFDT {
				dts, cto, samples, ok = baseDTS, firstCTO, sampleTotal, true
				return false
			}
			return true
		})
		return !ok
	})
	return dts, cto, samples, ok
}

// fmp4StartupFrameRate 估算首片的平均帧率。只有一片时使用 HLS 清单给出的时长。
func fmp4StartupFrameRate(dir, fragmentPrefix string, track fmp4VideoTrack, singleFragmentDuration float64) float64 {
	readTiming := func(name string) (uint64, uint64, bool) {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return 0, 0, false
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 256<<10))
		if err != nil {
			return 0, 0, false
		}
		dts, _, count, ok := parseFMP4FirstSampleTiming(data, track.trackID)
		return dts, count, ok
	}
	firstDTS, samples, firstOK := readTiming(fragmentPrefix + "000000.m4s")
	if !firstOK || samples == 0 || track.trackTimescale == 0 {
		return 0
	}
	if singleFragmentDuration > 0 {
		return float64(samples) / singleFragmentDuration
	}
	nextDTS, _, nextOK := readTiming(fragmentPrefix + "000001.m4s")
	if !nextOK || nextDTS <= firstDTS {
		return 0
	}
	return float64(samples) * float64(track.trackTimescale) / float64(nextDTS-firstDTS)
}
