package player

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

const (
	mkvEBMLProbeLimit      = 256 << 10 // 首次拉取前 256 KiB 解析文件头。
	mkvEBMLSectionInitRead = 64 << 10  // 远程定向读取单节时首次预取 64 KiB，省去先读 16B 头的额外 RTT。
	mkvEBMLSectionMaxBytes = 512 << 10 // 定向读取 Info/Tracks/Chapters 的上限。
	mkvMaxSeekAttachments  = 48        // 防止极端附件数量导致过多 Range 往返。
)

type mkvManifest struct {
	Tracks      []mkvTrack
	Chapters    []model.PlayerChapter
	Duration    float64
	SourceStart float64
}

type mkvRangeReader struct {
	ctx           context.Context
	target        string
	remote        bool
	sharedFontDir string
	fileMu        sync.Mutex
	file          *os.File
	headBuf       []byte
}

func (r *mkvRangeReader) close() {
	r.fileMu.Lock()
	defer r.fileMu.Unlock()
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
}

func (r *mkvRangeReader) readAt(offset, length int64) ([]byte, error) {
	if offset < 0 || length <= 0 {
		return nil, io.ErrUnexpectedEOF
	}
	if len(r.headBuf) > 0 && offset+length <= int64(len(r.headBuf)) {
		out := make([]byte, length)
		copy(out, r.headBuf[offset:offset+length])
		return out, nil
	}
	if !r.remote {
		r.fileMu.Lock()
		if r.file == nil {
			f, err := os.Open(r.target)
			if err != nil {
				r.fileMu.Unlock()
				return nil, err
			}
			r.file = f
		}
		f := r.file
		r.fileMu.Unlock()
		buf := make([]byte, length)
		n, err := f.ReadAt(buf, offset)
		if err != nil && err != io.EOF {
			return nil, err
		}
		if n == 0 {
			return nil, io.EOF
		}
		return buf[:n], nil
	}
	req, err := http.NewRequestWithContext(netproxy.PlaybackContext(r.ctx), http.MethodGet, r.target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
	client := netproxy.SharedHTTPClient(false, 0)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPartialContent {
		return io.ReadAll(io.LimitReader(resp.Body, length))
	}
	if resp.StatusCode == http.StatusOK && offset == 0 {
		return io.ReadAll(io.LimitReader(resp.Body, length))
	}
	return nil, io.ErrUnexpectedEOF
}

// loadCachedMKVAttachments 尝试从本地共享字体目录读取已缓存的附件元数据清单，
// 若所有对应字体文件均已就绪则直接复用，免去跨会话重启后的远程逐附件 Range 探测。
func loadCachedMKVAttachments(sharedFontDir string, baseTrackCount int) ([]mkvTrack, bool) {
	if sharedFontDir == "" {
		return nil, false
	}
	raw, err := os.ReadFile(filepath.Join(sharedFontDir, "attachments.json"))
	if err != nil {
		return nil, false
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		return nil, false
	}
	result := make([]mkvTrack, 0, len(names))
	for i, name := range names {
		var tr mkvTrack
		tr.Type = "attachment"
		tr.Tags.Filename = name
		ext := strings.ToLower(filepath.Ext(name))
		if ext == ".ttf" || ext == ".ttc" || ext == ".otf" {
			fontFile := filepath.Join(sharedFontDir, "font-"+strconv.Itoa(baseTrackCount+i)+ext)
			if info, statErr := os.Stat(fontFile); statErr != nil || info.Size() <= 0 {
				return nil, false
			}
		}
		result = append(result, tr)
	}
	return result, true
}

// saveCachedMKVAttachments 在本地共享字体目录记录附件文件名顺序，供下次播放同一片源时零 RTT 还原。
func saveCachedMKVAttachments(sharedFontDir string, attachmentTracks []mkvTrack) {
	if sharedFontDir == "" || len(attachmentTracks) == 0 {
		return
	}
	names := make([]string, 0, len(attachmentTracks))
	for _, tr := range attachmentTracks {
		if tr.Type == "attachment" {
			names = append(names, tr.Tags.Filename)
		}
	}
	if len(names) == 0 {
		return
	}
	if raw, err := json.Marshal(names); err == nil {
		_ = os.MkdirAll(sharedFontDir, 0o700)
		_ = os.WriteFile(filepath.Join(sharedFontDir, "attachments.json"), raw, 0o600)
	}
}

// probeMKVEBML 直接读取 MKV 头部 256 KiB 解析轨道、时长、章节与内封附件；
// 当遇到大字体附件超出 256 KiB 时，借助 SeekHead 定向跳过 FileData 正文仅扫描附件名，
// 只要任一关键元数据不完整或超出安全阈值即返回 false，由调用方无感回退到 ffprobe。
func probeMKVEBML(ctx context.Context, target string, remote bool, sharedFontDirs ...string) (mkvManifest, bool) {
	var sharedFontDir string
	if len(sharedFontDirs) > 0 {
		sharedFontDir = sharedFontDirs[0]
	}
	reader := &mkvRangeReader{ctx: ctx, target: target, remote: remote, sharedFontDir: sharedFontDir}
	defer reader.close()

	data, err := reader.readAt(0, mkvEBMLProbeLimit)
	if err != nil || len(data) < 32 {
		return mkvManifest{}, false
	}
	reader.headBuf = data
	return parseMKVEBMLManifest(data, reader)
}

func parseMKVEBMLManifest(data []byte, reader *mkvRangeReader) (mkvManifest, bool) {
	pos := 0
	id, size, hdrLen, unknown, ok := readEBMLHeader(data, pos)
	if !ok || id != 0x1A45DFA3 || unknown || pos+hdrLen+int(size) > len(data) {
		return mkvManifest{}, false
	}
	pos += hdrLen + int(size)

	id, segSize, hdrLen, segUnknown, ok := readEBMLHeader(data, pos)
	if !ok || id != 0x18538067 {
		return mkvManifest{}, false
	}
	segDataStart := pos + hdrLen
	segEnd := len(data)
	if !segUnknown && segDataStart+int(segSize) < segEnd {
		segEnd = segDataStart + int(segSize)
	}

	var (
		hasInfo          bool
		hasTracks        bool
		hasAttachments   bool
		hasChapters      bool
		hasCluster       bool
		clusterTimestamp uint64
		timestampScale   uint64 = 1_000_000 // Matroska 默认 1ms
		rawDuration      float64
		tracks           []mkvTrack
		attachmentTracks []mkvTrack
		chapters         []model.PlayerChapter
		seekPositions    = map[uint64]int64{}
		attachElemOffset int64 = -1
	)

	for p := segDataStart; p < segEnd; {
		eid, esize, ehdr, eunknown, eok := readEBMLHeader(data, p)
		if !eok {
			break
		}
		payloadStart := p + ehdr
		if eunknown {
			if eid == 0x1F43B675 {
				if ts, tsOK := readClusterFirstTimestamp(data[payloadStart:segEnd]); tsOK {
					hasCluster = true
					clusterTimestamp = ts
				}
			}
			break
		}
		if payloadStart+int(esize) > segEnd {
			switch eid {
			case 0x1941A469: // Attachments 在 256 KiB 内截断，记录绝对偏移供后续跳过 FileData 扫描
				attachElemOffset = int64(p)
			case 0x1549A966, 0x1654AE6B:
				return mkvManifest{}, false
			case 0x1F43B675:
				if ts, tsOK := readClusterFirstTimestamp(data[payloadStart:segEnd]); tsOK {
					hasCluster = true
					clusterTimestamp = ts
				}
			}
			break
		}
		payload := data[payloadStart : payloadStart+int(esize)]
		p = payloadStart + int(esize)

		switch eid {
		case 0x114D9B74: // SeekHead
			for sid, relOff := range parseMKVSeekHead(payload) {
				if _, exists := seekPositions[sid]; !exists {
					seekPositions[sid] = relOff
				}
			}
		case 0x1549A966: // Info
			ts, dur, okInfo := parseMKVInfo(payload)
			if !okInfo {
				return mkvManifest{}, false
			}
			if ts > 0 {
				timestampScale = ts
			}
			rawDuration = dur
			hasInfo = true
		case 0x1654AE6B: // Tracks
			parsed, okTracks := parseMKVTracks(payload)
			if !okTracks {
				return mkvManifest{}, false
			}
			tracks = parsed
			hasTracks = true
		case 0x1941A469: // Attachments
			att, okAtt := parseMKVAttachments(payload)
			if !okAtt {
				return mkvManifest{}, false
			}
			attachmentTracks = att
			hasAttachments = true
		case 0x1043A770: // Chapters
			chapters = parseMKVChapters(payload)
			hasChapters = true
		case 0x1F43B675: // Cluster
			if ts, tsOK := readClusterFirstTimestamp(payload); tsOK {
				hasCluster = true
				clusterTimestamp = ts
			}
			p = segEnd
		}
	}

	// 若 SeekHead 指向了位于 256 KiB 之后的 Info / Tracks / Chapters / Attachments，定向并发 Range 拉取。
	if reader != nil {
		readSection := func(elemID uint64) ([]byte, bool) {
			rel, ok := seekPositions[elemID]
			if !ok || rel < 0 {
				return nil, false
			}
			absOff := int64(segDataStart) + rel
			firstBuf, err := reader.readAt(absOff, mkvEBMLSectionInitRead)
			if err != nil || len(firstBuf) < 2 {
				return nil, false
			}
			gotID, sz, hLen, unk, hOK := readEBMLHeader(firstBuf, 0)
			if !hOK || gotID != elemID || unk || sz == 0 || int64(sz) > mkvEBMLSectionMaxBytes {
				return nil, false
			}
			totalNeeded := int64(hLen) + int64(sz)
			if int64(len(firstBuf)) >= totalNeeded {
				return firstBuf[hLen:totalNeeded], true
			}
			rest, err := reader.readAt(absOff+int64(len(firstBuf)), totalNeeded-int64(len(firstBuf)))
			if err != nil || int64(len(firstBuf)+len(rest)) < totalNeeded {
				return nil, false
			}
			full := make([]byte, int(sz))
			copied := copy(full, firstBuf[hLen:])
			copy(full[copied:], rest)
			return full, true
		}

		var wg sync.WaitGroup
		var infoPayload, tracksPayload, chaptersPayload []byte
		var infoOK, tracksOK, chaptersOK bool
		if !hasInfo {
			if _, ok := seekPositions[0x1549A966]; ok {
				wg.Add(1)
				go func() {
					defer wg.Done()
					infoPayload, infoOK = readSection(0x1549A966)
				}()
			}
		}
		if !hasTracks {
			if _, ok := seekPositions[0x1654AE6B]; ok {
				wg.Add(1)
				go func() {
					defer wg.Done()
					tracksPayload, tracksOK = readSection(0x1654AE6B)
				}()
			}
		}
		if !hasChapters {
			if _, ok := seekPositions[0x1043A770]; ok {
				wg.Add(1)
				go func() {
					defer wg.Done()
					chaptersPayload, chaptersOK = readSection(0x1043A770)
				}()
			}
		}
		wg.Wait()

		if !hasInfo && infoOK {
			if ts, dur, okInfo := parseMKVInfo(infoPayload); okInfo {
				if ts > 0 {
					timestampScale = ts
				}
				rawDuration = dur
				hasInfo = true
			}
		}
		if !hasTracks && tracksOK {
			if parsed, okTracks := parseMKVTracks(tracksPayload); okTracks {
				tracks = parsed
				hasTracks = true
			}
		}
		if !hasChapters && chaptersOK {
			chapters = parseMKVChapters(chaptersPayload)
			hasChapters = true
		}

		if !hasAttachments && hasTracks {
			if cachedAtt, okAtt := loadCachedMKVAttachments(reader.sharedFontDir, len(tracks)); okAtt {
				attachmentTracks = cachedAtt
				hasAttachments = true
			} else {
				if attachElemOffset < 0 {
					if rel, ok := seekPositions[0x1941A469]; ok && rel >= 0 {
						attachElemOffset = int64(segDataStart) + rel
					}
				}
				if attachElemOffset >= 0 {
					att, okAtt := scanMKVAttachmentsSkippingData(reader, attachElemOffset)
					if !okAtt {
						return mkvManifest{}, false
					}
					attachmentTracks = att
					hasAttachments = true
				}
			}
		}
	} else if _, wantsAtt := seekPositions[0x1941A469]; (wantsAtt || attachElemOffset >= 0) && !hasAttachments {
		return mkvManifest{}, false
	}

	if !hasInfo || !hasTracks || len(tracks) == 0 {
		return mkvManifest{}, false
	}
	durationSec := rawDuration * float64(timestampScale) / 1e9
	if durationSec <= 0 || math.IsNaN(durationSec) || math.IsInf(durationSec, 0) {
		return mkvManifest{}, false
	}
	if hasCluster && clusterTimestamp != 0 {
		return mkvManifest{}, false
	}

	allTracks := make([]mkvTrack, 0, len(tracks)+len(attachmentTracks))
	for i := range tracks {
		tracks[i].Index = len(allTracks)
		allTracks = append(allTracks, tracks[i])
	}
	for i := range attachmentTracks {
		attachmentTracks[i].Index = len(allTracks)
		allTracks = append(allTracks, attachmentTracks[i])
	}
	if reader != nil && len(attachmentTracks) > 0 {
		saveCachedMKVAttachments(reader.sharedFontDir, attachmentTracks)
	}
	return mkvManifest{
		Tracks:      allTracks,
		Chapters:    chapters,
		Duration:    durationSec,
		SourceStart: 0,
	}, true
}

// scanMKVAttachmentsSkippingData 通过跳过每个 AttachedFile 的 FileData(0x465C) 字节正文，
// 仅用少量小块 Range 读取快速枚举所有附件文件名与流索引，避免下载几十 MB 字体正文。
func scanMKVAttachmentsSkippingData(reader *mkvRangeReader, attachAbsOffset int64) ([]mkvTrack, bool) {
	hdrBuf, err := reader.readAt(attachAbsOffset, 16)
	if err != nil {
		return nil, false
	}
	eid, esize, ehdr, unk, ok := readEBMLHeader(hdrBuf, 0)
	if !ok || eid != 0x1941A469 || unk || esize == 0 {
		return nil, false
	}
	cur := attachAbsOffset + int64(ehdr)
	end := cur + int64(esize)
	var result []mkvTrack
	for cur < end {
		if len(result) >= mkvMaxSeekAttachments {
			return nil, false
		}
		chunkLen := min(int64(4096), end-cur)
		buf, err := reader.readAt(cur, chunkLen)
		if err != nil || len(buf) < 2 {
			return nil, false
		}
		fid, fsize, fhdr, funk, fok := readEBMLHeader(buf, 0)
		if !fok || funk {
			return nil, false
		}
		nextFile := cur + int64(fhdr) + int64(fsize)
		if nextFile > end {
			return nil, false
		}
		if fid == 0x61A7 { // AttachedFile
			filename, fnOK := scanAttachedFileName(reader, cur+int64(fhdr), nextFile, buf[fhdr:])
			if !fnOK {
				return nil, false
			}
			var t mkvTrack
			t.Type = "attachment"
			t.Tags.Filename = filename
			result = append(result, t)
		}
		cur = nextFile
	}
	return result, true
}

func scanAttachedFileName(reader *mkvRangeReader, start, end int64, preloaded []byte) (string, bool) {
	var filename string
	cur := start
	for cur < end {
		var buf []byte
		rel := cur - start
		if rel >= 0 && int(rel)+16 <= len(preloaded) {
			buf = preloaded[rel:]
		} else {
			var err error
			buf, err = reader.readAt(cur, min(int64(1024), end-cur))
			if err != nil || len(buf) < 2 {
				return "", false
			}
		}
		aid, asize, ahdr, aunk, aok := readEBMLHeader(buf, 0)
		if !aok || aunk {
			return "", false
		}
		valStart := cur + int64(ahdr)
		valEnd := valStart + int64(asize)
		if valEnd > end {
			return "", false
		}
		if aid == 0x466E { // FileName
			if int(asize) > 4096 {
				return "", false
			}
			if len(buf) >= ahdr+int(asize) {
				filename = strings.TrimRight(string(buf[ahdr:ahdr+int(asize)]), "\x00")
			} else {
				nameBytes, err := reader.readAt(valStart, int64(asize))
				if err != nil {
					return "", false
				}
				filename = strings.TrimRight(string(nameBytes), "\x00")
			}
			return filename, true
		}
		// 跳过 FileData(0x465C) 及其他非文件名字段，不读取字体正文。
		cur = valEnd
	}
	return filename, true
}

func readEBMLHeader(data []byte, pos int) (id uint64, size uint64, headerLen int, unknown bool, ok bool) {
	id, idLen, ok := readEBMLVint(data, pos, false)
	if !ok {
		return 0, 0, 0, false, false
	}
	size, sizeLen, ok := readEBMLVint(data, pos+idLen, true)
	if !ok {
		return 0, 0, 0, false, false
	}
	allOnes := (uint64(1) << (7 * sizeLen)) - 1
	return id, size, idLen + sizeLen, size == allOnes, true
}

func readEBMLVint(data []byte, pos int, maskLeadingBit bool) (val uint64, length int, ok bool) {
	if pos >= len(data) {
		return 0, 0, false
	}
	first := data[pos]
	if first == 0 {
		return 0, 0, false
	}
	length = 1
	for mask := byte(0x80); first&mask == 0; mask >>= 1 {
		length++
		if length > 8 {
			return 0, 0, false
		}
	}
	if pos+length > len(data) {
		return 0, 0, false
	}
	if maskLeadingBit {
		val = uint64(first & ((byte(1) << (8 - length)) - 1))
	} else {
		val = uint64(first)
	}
	for i := 1; i < length; i++ {
		val = (val << 8) | uint64(data[pos+i])
	}
	return val, length, true
}

func readEBMLUint(data []byte) uint64 {
	var v uint64
	for _, b := range data {
		v = (v << 8) | uint64(b)
	}
	return v
}

func readEBMLFloat(data []byte) (float64, bool) {
	switch len(data) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(data))), true
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(data)), true
	default:
		return 0, false
	}
}

func iterEBMLElements(data []byte, fn func(id uint64, payload []byte) bool) bool {
	for p := 0; p < len(data); {
		id, size, hdr, unknown, ok := readEBMLHeader(data, p)
		if !ok || unknown || p+hdr+int(size) > len(data) {
			return false
		}
		if !fn(id, data[p+hdr:p+hdr+int(size)]) {
			return true
		}
		p += hdr + int(size)
	}
	return true
}

func parseMKVSeekHead(data []byte) map[uint64]int64 {
	positions := map[uint64]int64{}
	iterEBMLElements(data, func(id uint64, payload []byte) bool {
		if id != 0x4DBB { // Seek
			return true
		}
		var seekID uint64
		var seekPos int64 = -1
		iterEBMLElements(payload, func(sid uint64, sp []byte) bool {
			switch sid {
			case 0x53AB: // SeekID
				seekID = readEBMLUint(sp)
			case 0x53AC: // SeekPosition
				seekPos = int64(readEBMLUint(sp))
			}
			return true
		})
		if seekID != 0 && seekPos >= 0 {
			positions[seekID] = seekPos
		}
		return true
	})
	return positions
}

func parseMKVInfo(data []byte) (timestampScale uint64, duration float64, ok bool) {
	timestampScale = 1_000_000
	var hasDuration bool
	valid := iterEBMLElements(data, func(id uint64, payload []byte) bool {
		switch id {
		case 0x2AD7B1: // TimestampScale
			if len(payload) > 0 && len(payload) <= 8 {
				timestampScale = readEBMLUint(payload)
			}
		case 0x4489: // Duration
			if v, vok := readEBMLFloat(payload); vok {
				duration = v
				hasDuration = true
			}
		}
		return true
	})
	return timestampScale, duration, valid && hasDuration
}

func parseMKVChapters(data []byte) []model.PlayerChapter {
	var chapters []model.PlayerChapter
	iterEBMLElements(data, func(id uint64, payload []byte) bool {
		if id != 0x45B9 { // EditionEntry
			return true
		}
		iterEBMLElements(payload, func(aid uint64, ap []byte) bool {
			if aid != 0xB6 { // ChapterAtom
				return true
			}
			var startNS uint64
			var hasStart bool
			var title string
			iterEBMLElements(ap, func(cid uint64, cp []byte) bool {
				switch cid {
				case 0x91: // ChapterTimeStart (nanoseconds)
					startNS = readEBMLUint(cp)
					hasStart = true
				case 0x80: // ChapterDisplay
					if title != "" {
						return true
					}
					iterEBMLElements(cp, func(did uint64, dp []byte) bool {
						if did == 0x85 { // ChapString
							title = strings.TrimSpace(strings.TrimRight(string(dp), "\x00"))
							return false
						}
						return true
					})
				}
				return true
			})
			if hasStart {
				if title == "" {
					title = fmt.Sprintf("第 %d 章", len(chapters)+1)
				}
				chapters = append(chapters, model.PlayerChapter{
					Title: title,
					Time:  float64(startNS) / 1e9,
				})
			}
			return true
		})
		return len(chapters) == 0 // 仅使用首个有效 Edition
	})
	sort.SliceStable(chapters, func(i, j int) bool { return chapters[i].Time < chapters[j].Time })
	return chapters
}

func parseMKVTracks(data []byte) ([]mkvTrack, bool) {
	var tracks []mkvTrack
	okAll := true
	valid := iterEBMLElements(data, func(id uint64, payload []byte) bool {
		if id != 0xAE { // TrackEntry
			return true
		}
		track, ok := parseMKVTrackEntry(payload)
		if !ok {
			okAll = false
			return false
		}
		tracks = append(tracks, track)
		return true
	})
	return tracks, valid && okAll && len(tracks) > 0
}

func parseMKVTrackEntry(data []byte) (mkvTrack, bool) {
	var (
		trackType    uint64
		codecID      string
		codecPrivate []byte
		name         string
		lang         string
		langBCP47    string
		dvProfile    int
		dvCompatID   int
		channels     int
	)
	valid := iterEBMLElements(data, func(id uint64, payload []byte) bool {
		switch id {
		case 0x83: // TrackType
			trackType = readEBMLUint(payload)
		case 0x86: // CodecID
			codecID = strings.TrimRight(string(payload), "\x00")
		case 0x63A2: // CodecPrivate
			codecPrivate = payload
		case 0x536E: // Name
			name = strings.TrimRight(string(payload), "\x00")
		case 0x22B59C: // Language
			lang = strings.TrimRight(string(payload), "\x00")
		case 0x22B59D: // LanguageBCP47
			langBCP47 = strings.TrimRight(string(payload), "\x00")
		case 0xE1: // Audio
			iterEBMLElements(payload, func(aid uint64, ap []byte) bool {
				if aid == 0x9F { // Channels
					channels = int(readEBMLUint(ap))
				}
				return true
			})
		case 0x41E4: // BlockAdditionMapping（Matroska 杜比视界 dvcC/dvvC 配置盒）
			if prof, compat, ok := parseMKVBlockAdditionDV(payload); ok {
				dvProfile = prof
				dvCompatID = compat
			}
		}
		return true
	})
	if !valid || codecID == "" {
		return mkvTrack{}, false
	}

	var track mkvTrack
	track.DVProfile = dvProfile
	track.DVCompatID = dvCompatID
	track.Tags.Title = name
	if langBCP47 != "" {
		track.Tags.Language = langBCP47
	} else {
		track.Tags.Language = lang
	}

	switch trackType {
	case 1: // video
		track.Type = "video"
		switch codecID {
		case "V_MPEG4/ISO/AVC":
			track.Codec = "h264"
			pixFmt, ok := parseAVCCPixelFormat(codecPrivate)
			if !ok {
				return mkvTrack{}, false
			}
			track.PixelFormat = pixFmt
		case "V_MPEGH/ISO/HEVC":
			track.Codec = "hevc"
			pixFmt, ok := parseHVCCPixelFormat(codecPrivate)
			if !ok {
				return mkvTrack{}, false
			}
			track.PixelFormat = pixFmt
		case "V_AV1":
			track.Codec = "av1"
			pixFmt, ok := parseAV1CPixelFormat(codecPrivate)
			if !ok {
				return mkvTrack{}, false
			}
			track.PixelFormat = pixFmt
		default:
			return mkvTrack{}, false
		}
	case 2: // audio
		track.Type = "audio"
		if channels <= 0 {
			channels = 2
		}
		track.Channels = channels
		switch {
		case codecID == "A_AAC" || strings.HasPrefix(codecID, "A_AAC/"):
			track.Codec = "aac"
		case codecID == "A_ALAC":
			track.Codec = "alac"
		case codecID == "A_AC3":
			track.Codec = "ac3"
		case codecID == "A_EAC3":
			track.Codec = "eac3"
		case codecID == "A_FLAC":
			track.Codec = "flac"
		case codecID == "A_OPUS":
			track.Codec = "opus"
		case codecID == "A_VORBIS":
			track.Codec = "vorbis"
		case codecID == "A_DTS" || strings.HasPrefix(codecID, "A_DTS/"):
			track.Codec = "dts"
		case codecID == "A_TRUEHD":
			track.Codec = "truehd"
		case codecID == "A_MPEG/L3":
			track.Codec = "mp3"
		default:
			return mkvTrack{}, false
		}
	case 17: // subtitle
		track.Type = "subtitle"
		switch codecID {
		case "S_TEXT/ASS":
			track.Codec = "ass"
		case "S_TEXT/SSA":
			track.Codec = "ssa"
		case "S_TEXT/UTF8":
			track.Codec = "subrip"
		case "S_TEXT/WEBVTT":
			track.Codec = "webvtt"
		case "S_HDMV/PGS":
			track.Codec = "hdmv_pgs_subtitle"
		case "S_VOBSUB":
			track.Codec = "dvd_subtitle"
		default:
			return mkvTrack{}, false
		}
	default:
		return mkvTrack{}, false
	}
	return track, true
}

// parseMKVBlockAdditionDV 解析 Matroska BlockAdditionMapping 中的 dvcC/dvvC 杜比视界配置盒。
func parseMKVBlockAdditionDV(data []byte) (profile, compatID int, ok bool) {
	var addType uint64
	var extra []byte
	iterEBMLElements(data, func(id uint64, payload []byte) bool {
		switch id {
		case 0x41E7: // BlockAddIDType
			addType = readEBMLUint(payload)
		case 0x41ED: // BlockAddIDExtraData
			extra = payload
		}
		return true
	})
	// 0x64766343 = "dvcC", 0x64767643 = "dvvC"
	if (addType != 0x64766343 && addType != 0x64767643) || len(extra) < 5 {
		return 0, 0, false
	}
	return parseDOVIConfigRecord(extra)
}

// parseDOVIConfigRecord 解析标准 DOVIDecoderConfigurationRecord，提取 dv_profile 与兼容信号 ID。
func parseDOVIConfigRecord(rec []byte) (profile, compatID int, ok bool) {
	if len(rec) < 5 {
		return 0, 0, false
	}
	w := binary.BigEndian.Uint16(rec[2:4])
	prof := int((w >> 9) & 0x7F)
	compat := int((rec[4] >> 4) & 0x0F)
	if prof <= 0 {
		return 0, 0, false
	}
	return prof, compat, true
}

func parseAVCCPixelFormat(avcc []byte) (string, bool) {
	if len(avcc) < 4 || avcc[0] != 1 {
		return "", false
	}
	switch avcc[1] {
	case 66, 77, 88, 100: // Baseline / Main / Extended / High (8-bit 4:2:0)
		return "yuv420p", true
	default:
		return "", false
	}
}

func parseHVCCPixelFormat(hvcc []byte) (string, bool) {
	if len(hvcc) < 23 || hvcc[0] != 1 {
		return "", false
	}
	chromaFormat := hvcc[16] & 0x03
	bitDepthLuma := (hvcc[17] & 0x07) + 8
	if chromaFormat != 1 {
		return "", false
	}
	switch bitDepthLuma {
	case 8:
		return "yuv420p", true
	case 10:
		return "yuv420p10le", true
	default:
		return "", false
	}
}

// parseAV1CPixelFormat 从 AV1CodecConfigurationRecord 解析 Main Profile 8/10-bit 4:2:0。
func parseAV1CPixelFormat(av1c []byte) (string, bool) {
	if len(av1c) < 4 || av1c[0] != 0x81 {
		return "", false
	}
	seqProfile := (av1c[1] >> 5) & 0x07
	highBitdepth := (av1c[2] >> 6) & 0x01
	twelveBit := (av1c[2] >> 5) & 0x01
	monochrome := (av1c[2] >> 4) & 0x01
	subX := (av1c[2] >> 3) & 0x01
	subY := (av1c[2] >> 2) & 0x01
	if seqProfile != 0 || twelveBit != 0 || monochrome != 0 || subX != 1 || subY != 1 {
		return "", false
	}
	if highBitdepth == 1 {
		return "yuv420p10le", true
	}
	return "yuv420p", true
}

func parseMKVAttachments(data []byte) ([]mkvTrack, bool) {
	var result []mkvTrack
	valid := iterEBMLElements(data, func(id uint64, payload []byte) bool {
		if id != 0x61A7 { // AttachedFile
			return true
		}
		var filename string
		iterEBMLElements(payload, func(aid uint64, ap []byte) bool {
			if aid == 0x466E { // FileName
				filename = strings.TrimRight(string(ap), "\x00")
				return false
			}
			return true
		})
		var t mkvTrack
		t.Type = "attachment"
		t.Tags.Filename = filename
		result = append(result, t)
		return true
	})
	return result, valid
}

func readClusterFirstTimestamp(data []byte) (uint64, bool) {
	for p := 0; p < len(data); {
		id, size, hdr, unknown, ok := readEBMLHeader(data, p)
		if !ok || unknown || p+hdr+int(size) > len(data) {
			return 0, false
		}
		if id == 0xE7 { // Cluster Timestamp
			return readEBMLUint(data[p+hdr : p+hdr+int(size)]), true
		}
		p += hdr + int(size)
	}
	return 0, false
}
