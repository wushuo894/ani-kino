package bluray

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"golift.io/udf"
)

// segment 描述拼接流中的单个连续 .m2ts 片段。
type segment struct {
	reader io.ReaderAt
	offset int64 // 在整个拼接流中的起始逻辑偏移
	size   int64
}

// Stream 将蓝光主正片的一个或多个 .m2ts 片段虚拟拼接为单一可随机定位的 io.ReadSeeker。
type Stream struct {
	segments    []segment
	totalSize   int64
	pos         int64
	durationSec float64
	playlist    string
	closers     []io.Closer
}

// Size 返回虚拟拼接流的总字节数。
func (s *Stream) Size() int64 {
	return s.totalSize
}

// DurationSec 返回主正片 MPLS 解析得到的预估时长（秒）。
func (s *Stream) DurationSec() float64 {
	return s.durationSec
}

// PlaylistName 返回当前选中的 MPLS 文件名（降级直选最大 m2ts 时为该文件名）。
func (s *Stream) PlaylistName() string {
	return s.playlist
}

// Clone 返回共享只读片段定义但拥有独立读取游标的新 Stream，供并发 HTTP Range 请求安全复用。
func (s *Stream) Clone() *Stream {
	return &Stream{
		segments:    s.segments,
		totalSize:   s.totalSize,
		pos:         0,
		durationSec: s.durationSec,
		playlist:    s.playlist,
	}
}

// Read 实现 io.Reader，自动跨越多个 .m2ts 片段无缝读取。
func (s *Stream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if s.pos >= s.totalSize {
		return 0, io.EOF
	}
	idx := s.findSegment(s.pos)
	if idx < 0 {
		return 0, io.EOF
	}
	seg := s.segments[idx]
	localOff := s.pos - seg.offset
	remain := seg.size - localOff
	toRead := len(p)
	if int64(toRead) > remain {
		toRead = int(remain)
	}
	n, err := seg.reader.ReadAt(p[:toRead], localOff)
	s.pos += int64(n)
	if err == io.EOF && s.pos < s.totalSize {
		// 当前片段已读完，但后面还有后续片段，继续由下次 Read 读取下一片段
		err = nil
	}
	return n, err
}

// Seek 实现 io.Seeker，支持 libmpv / http.ServeContent 任意位置拖动进度。
func (s *Stream) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = s.pos + offset
	case io.SeekEnd:
		next = s.totalSize + offset
	default:
		return 0, errors.New("invalid whence")
	}
	if next < 0 {
		return 0, errors.New("negative seek position")
	}
	s.pos = next
	return s.pos, nil
}

// Close 释放底层打开的文件或网络句柄。
func (s *Stream) Close() error {
	var firstErr error
	for _, c := range s.closers {
		if c == nil {
			continue
		}
		if err := c.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	s.closers = nil
	return firstErr
}

func (s *Stream) findSegment(pos int64) int {
	// 二分查找包含 pos 的片段
	lo, hi := 0, len(s.segments)-1
	for lo <= hi {
		mid := (lo + hi) / 2
		seg := s.segments[mid]
		if pos < seg.offset {
			hi = mid - 1
		} else if pos >= seg.offset+seg.size {
			lo = mid + 1
		} else {
			return mid
		}
	}
	return -1
}

// newConcatStream 将有序片段组装为 Stream。
func newConcatStream(segs []segment, durSec float64, playlist string, closers ...io.Closer) (*Stream, error) {
	if len(segs) == 0 {
		return nil, errors.New("未找到可播放的蓝光视频片段")
	}
	var off int64
	for i := range segs {
		segs[i].offset = off
		off += segs[i].size
	}
	return &Stream{
		segments:    segs,
		totalSize:   off,
		durationSec: durSec,
		playlist:    playlist,
		closers:     closers,
	}, nil
}

// CachedReaderAt 为远程 io.ReaderAt（SMB/NFS/WebDAV/OpenList）提供 64KB 分块 LRU 缓存，
// 避免 UDF 2.50 解析大量 2KB 扇区时触发高频小包网络往返。
type CachedReaderAt struct {
	src       io.ReaderAt
	blockSize int64
	maxBlocks int

	mu     sync.Mutex
	blocks map[int64]*cacheBlock
	order  []int64
}

type cacheBlock struct {
	data []byte
	eof  bool
}

// NewCachedReaderAt 构造带分块缓存的 ReaderAt。
func NewCachedReaderAt(src io.ReaderAt, blockSize int64, maxBlocks int) *CachedReaderAt {
	if blockSize <= 0 {
		blockSize = 64 * 1024
	}
	if maxBlocks <= 0 {
		maxBlocks = 64
	}
	return &CachedReaderAt{
		src:       src,
		blockSize: blockSize,
		maxBlocks: maxBlocks,
		blocks:    make(map[int64]*cacheBlock, maxBlocks),
	}
}

// ReadAt 实现 io.ReaderAt。
func (c *CachedReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	// 单次大块读取（例如播放视频流 256KB+）直接透传底层，避免污染元数据缓存
	if int64(len(p)) > c.blockSize*2 {
		return c.src.ReadAt(p, off)
	}

	total := 0
	for total < len(p) {
		curOff := off + int64(total)
		blkIdx := curOff / c.blockSize
		inBlk := int(curOff % c.blockSize)

		blk, err := c.getBlock(blkIdx)
		if err != nil && len(blk.data) == 0 {
			return total, err
		}
		if inBlk >= len(blk.data) {
			if total > 0 {
				return total, io.EOF
			}
			return 0, io.EOF
		}
		n := copy(p[total:], blk.data[inBlk:])
		total += n
		if inBlk+n >= len(blk.data) && blk.eof {
			if total < len(p) {
				return total, io.EOF
			}
			break
		}
	}
	return total, nil
}

func (c *CachedReaderAt) getBlock(blkIdx int64) (*cacheBlock, error) {
	c.mu.Lock()
	if blk, ok := c.blocks[blkIdx]; ok {
		c.mu.Unlock()
		return blk, nil
	}
	c.mu.Unlock()

	buf := make([]byte, c.blockSize)
	n, err := c.src.ReadAt(buf, blkIdx*c.blockSize)
	if err != nil && !errors.Is(err, io.EOF) && n == 0 {
		return &cacheBlock{}, err
	}
	blk := &cacheBlock{
		data: buf[:n],
		eof:  errors.Is(err, io.EOF) || int64(n) < c.blockSize,
	}

	c.mu.Lock()
	if len(c.blocks) >= c.maxBlocks && len(c.order) > 0 {
		evict := c.order[0]
		c.order = c.order[1:]
		delete(c.blocks, evict)
	}
	c.blocks[blkIdx] = blk
	c.order = append(c.order, blkIdx)
	c.mu.Unlock()
	return blk, nil
}

// OpenISO 从任意 io.ReaderAt（本地文件或远程 SMB/NFS/WebDAV/OpenList 流）挂载 UDF 2.50/2.60 蓝光 ISO 并返回主正片虚拟流。
func OpenISO(r io.ReaderAt, closer io.Closer) (*Stream, error) {
	if r == nil {
		return nil, errors.New("ISO 读取器为空")
	}
	cached := NewCachedReaderAt(r, 64*1024, 96)
	u, err := udf.NewUdfFromReader(cached)
	if err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, fmt.Errorf("解析蓝光 ISO（UDF）失败：%w", err)
	}

	rootFiles, err := u.ReadDir(nil)
	if err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, fmt.Errorf("读取 ISO 根目录失败：%w", err)
	}

	bdmvDir, ok := findUDFChild(rootFiles, "BDMV")
	if !ok || !bdmvDir.IsDir() {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, errors.New("该 ISO 不包含 BDMV 蓝光目录（暂不支持 DVD 或数据镜像）")
	}
	bdmvFiles, err := bdmvDir.ReadDir()
	if err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, fmt.Errorf("读取 BDMV 目录失败：%w", err)
	}

	streamDir, ok := findUDFChild(bdmvFiles, "STREAM")
	if !ok || !streamDir.IsDir() {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, errors.New("BDMV 缺少 STREAM 视频流目录")
	}
	streamEntries, err := streamDir.ReadDir()
	if err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, fmt.Errorf("读取 BDMV/STREAM 目录失败：%w", err)
	}

	// 建立 clipName（如 "00001"）到 UDF File 的快速映射
	streamMap := make(map[string]udf.File, len(streamEntries))
	var largestFile *udf.File
	var largestSize int64
	for i := range streamEntries {
		f := streamEntries[i]
		if f.IsDir() {
			continue
		}
		upper := strings.ToUpper(f.Name())
		if !strings.HasSuffix(upper, ".M2TS") && !strings.HasSuffix(upper, ".MTS") {
			continue
		}
		stem := strings.TrimSuffix(upper, filepath.Ext(upper))
		streamMap[stem] = f
		if sz := f.Size(); sz > largestSize {
			largestSize = sz
			cp := f
			largestFile = &cp
		}
	}
	if len(streamMap) == 0 {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, errors.New("BDMV/STREAM 中未找到 .m2ts 视频文件")
	}

	// 解析 PLAYLIST/*.mpls，选出主正片
	var playlists []Playlist
	if plDir, ok := findUDFChild(bdmvFiles, "PLAYLIST"); ok && plDir.IsDir() {
		if plEntries, err := plDir.ReadDir(); err == nil {
			for _, pf := range plEntries {
				if pf.IsDir() || !strings.HasSuffix(strings.ToUpper(pf.Name()), ".MPLS") {
					continue
				}
				if pf.Size() <= 0 || pf.Size() > 4*1024*1024 {
					continue
				}
				sr, err := pf.NewReader()
				if err != nil {
					continue
				}
				raw, err := io.ReadAll(sr)
				if err != nil {
					continue
				}
				if pl, err := ParseMPLS(pf.Name(), raw); err == nil {
					playlists = append(playlists, pl)
				}
			}
		}
	}

	if mainPL, ok := SelectMainPlaylist(playlists); ok {
		segs := make([]segment, 0, len(mainPL.Items))
		for _, it := range mainPL.Items {
			uf, exists := streamMap[strings.ToUpper(it.ClipName)]
			if !exists {
				continue
			}
			sr, err := uf.NewReader()
			if err != nil || sr.Size() <= 0 {
				continue
			}
			// 将视频读取直连底层 r（跳过元数据缓存）以获得最佳流媒体吞吐
			fileOff, offErr := uf.GetFileOffset()
			var readerAt io.ReaderAt = sr
			if offErr == nil && fileOff >= 0 {
				readerAt = io.NewSectionReader(r, fileOff, sr.Size())
			}
			segs = append(segs, segment{
				reader: readerAt,
				size:   sr.Size(),
			})
		}
		if len(segs) > 0 {
			return newConcatStream(segs, mainPL.DurationSec, mainPL.Name, closer)
		}
	}

	// 兜底：若 MPLS 解析为空，直接播放体积最大的 .m2ts 文件
	if largestFile != nil {
		sr, err := largestFile.NewReader()
		if err == nil && sr.Size() > 0 {
			fileOff, offErr := largestFile.GetFileOffset()
			var readerAt io.ReaderAt = sr
			if offErr == nil && fileOff >= 0 {
				readerAt = io.NewSectionReader(r, fileOff, sr.Size())
			}
			return newConcatStream([]segment{{reader: readerAt, size: sr.Size()}}, 0, largestFile.Name(), closer)
		}
	}

	if closer != nil {
		_ = closer.Close()
	}
	return nil, errors.New("无法从蓝光 ISO 中定位可播放视频流")
}

// OpenLocalISO 打开本地磁盘上的蓝光 .iso 文件。
func OpenLocalISO(isoPath string) (*Stream, error) {
	f, err := os.Open(isoPath)
	if err != nil {
		return nil, err
	}
	return OpenISO(f, f)
}

func findUDFChild(files []udf.File, target string) (udf.File, bool) {
	for _, f := range files {
		if strings.EqualFold(f.Name(), target) {
			return f, true
		}
	}
	return udf.File{}, false
}

// OpenLocalBDMVDir 打开本地解压后的 BDMV 目录（传入包含 BDMV 子目录的路径或 BDMV 目录本身）。
func OpenLocalBDMVDir(dirPath string) (*Stream, error) {
	bdmvDir := dirPath
	if !strings.EqualFold(filepath.Base(bdmvDir), "BDMV") {
		cand := filepath.Join(dirPath, "BDMV")
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			bdmvDir = cand
		}
	}
	streamDir := filepath.Join(bdmvDir, "STREAM")
	entries, err := os.ReadDir(streamDir)
	if err != nil {
		return nil, fmt.Errorf("无法读取 BDMV/STREAM 目录：%w", err)
	}

	streamMap := make(map[string]string)
	type fileSizeEntry struct {
		path string
		size int64
	}
	var allM2TS []fileSizeEntry
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		upper := strings.ToUpper(e.Name())
		if !strings.HasSuffix(upper, ".M2TS") && !strings.HasSuffix(upper, ".MTS") {
			continue
		}
		full := filepath.Join(streamDir, e.Name())
		info, err := e.Info()
		if err != nil || info.Size() <= 0 {
			continue
		}
		stem := strings.TrimSuffix(upper, filepath.Ext(upper))
		streamMap[stem] = full
		allM2TS = append(allM2TS, fileSizeEntry{path: full, size: info.Size()})
	}
	if len(allM2TS) == 0 {
		return nil, errors.New("BDMV/STREAM 中未找到 .m2ts 视频文件")
	}

	var playlists []Playlist
	plDir := filepath.Join(bdmvDir, "PLAYLIST")
	if plEntries, err := os.ReadDir(plDir); err == nil {
		for _, pe := range plEntries {
			if pe.IsDir() || !strings.HasSuffix(strings.ToUpper(pe.Name()), ".MPLS") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(plDir, pe.Name()))
			if err != nil {
				continue
			}
			if pl, err := ParseMPLS(pe.Name(), raw); err == nil {
				playlists = append(playlists, pl)
			}
		}
	}

	if mainPL, ok := SelectMainPlaylist(playlists); ok {
		var segs []segment
		var closers []io.Closer
		for _, it := range mainPL.Items {
			fp, ok := streamMap[strings.ToUpper(it.ClipName)]
			if !ok {
				continue
			}
			f, err := os.Open(fp)
			if err != nil {
				continue
			}
			info, err := f.Stat()
			if err != nil || info.Size() <= 0 {
				_ = f.Close()
				continue
			}
			segs = append(segs, segment{reader: f, size: info.Size()})
			closers = append(closers, f)
		}
		if len(segs) > 0 {
			return newConcatStream(segs, mainPL.DurationSec, mainPL.Name, closers...)
		}
	}

	sort.Slice(allM2TS, func(i, j int) bool { return allM2TS[i].size > allM2TS[j].size })
	f, err := os.Open(allM2TS[0].path)
	if err != nil {
		return nil, err
	}
	return newConcatStream([]segment{{reader: f, size: allM2TS[0].size}}, 0, filepath.Base(allM2TS[0].path), f)
}
