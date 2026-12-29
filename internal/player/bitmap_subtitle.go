package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

type bitmapSubtitleFrame struct {
	ms   int64
	file string
}

type bitmapSubtitle struct {
	dir    string
	cancel context.CancelFunc
	mu     sync.RWMutex
	frames []bitmapSubtitleFrame
	rev    uint64
}

// frameAt 线程安全地按毫秒时间戳二分查找当前应显示的位图帧路径与唯一版本号。
func (s *bitmapSubtitle) frameAt(ms int64) (file string, token int) {
	if s == nil {
		return "", -1
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := sort.Search(len(s.frames), func(i int) bool { return s.frames[i].ms > ms }) - 1
	if idx < 0 {
		return "", -1
	}
	return s.frames[idx].file, idx
}

// isBitmapSubtitle 判断 FFmpeg 能按原始位图及时间戳导出的字幕格式。
func isBitmapSubtitle(format string) bool {
	switch format {
	case "sup", "pgs", "hdmv_pgs_subtitle", "idx", "vobsub", "dvd_subtitle", "dvbsub", "dvb_subtitle", "mks":
		return true
	default:
		return false
	}
}

// resolveVobSubIndex 在用户选择本地 VobSub 数据文件时打开同名索引，保留调色板和语言轨。
func resolveVobSubIndex(source string) string {
	if !filepath.IsAbs(source) || !strings.EqualFold(filepath.Ext(source), ".sub") {
		return source
	}
	index := strings.TrimSuffix(source, filepath.Ext(source)) + ".idx"
	if info, err := os.Stat(index); err == nil && info.Mode().IsRegular() {
		return index
	}
	return source
}

// CoalesceVobSubTracks 将同名 IDX/SUB 交给一个轨道，保留没有索引的独立文本 SUB。
func CoalesceVobSubTracks(tracks []model.SubtitleTrack) []model.SubtitleTrack {
	indices := make(map[string]bool)
	pairs := make(map[string]string)
	for _, track := range tracks {
		source := subtitleSource(track)
		key, ext := subtitlePairKey(source)
		switch ext {
		case ".idx":
			indices[key] = true
		case ".sub":
			pairs[key] = source
		}
	}
	if len(indices) == 0 {
		return tracks
	}
	filtered := make([]model.SubtitleTrack, 0, len(tracks))
	for _, track := range tracks {
		key, ext := subtitlePairKey(subtitleSource(track))
		if ext != ".sub" || !indices[key] {
			if ext == ".idx" && track.CompanionURL == "" {
				track.CompanionURL = pairs[key]
			}
			filtered = append(filtered, track)
		}
	}
	return filtered
}

// subtitlePairKey 按同一来源和文件名匹配配对文件，不使用各自不同的 URL 签名。
func subtitlePairKey(source string) (string, string) {
	if !filepath.IsAbs(source) {
		if parsed, err := url.Parse(source); err == nil && parsed.Scheme != "" {
			parsed.RawQuery, parsed.Fragment = "", ""
			source = parsed.String()
		}
	}
	ext := filepath.Ext(source)
	return strings.TrimSuffix(source, ext), strings.ToLower(ext)
}

// prepareBitmapSubtitle 让 FFmpeg 把图形字幕导出到带原时间戳的透明帧，不重编码视频。
// 断流、取消或过慢的位图准备都不会阻塞后续起播。
func prepareBitmapSubtitle(ctx context.Context, track model.SubtitleTrack, cacheDir string) (*bitmapSubtitle, error) {
	bin := findMKVTool("ffmpeg")
	if bin == "" {
		return nil, errors.New("图形字幕需要 FFmpeg")
	}
	source := resolveVobSubIndex(subtitleSource(track))
	input, remote, err := mkvInput(source)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(cacheDir, "avplayer-bitmap-")
	if err != nil {
		return nil, errors.New("无法创建图形字幕缓存")
	}
	ready := false
	defer func() {
		if !ready {
			_ = os.RemoveAll(dir)
		}
	}()
	budget := 20 * time.Second
	inputArgs := []string{"-protocol_whitelist", "file"}
	if remote {
		budget = 12 * time.Second
		inputArgs = []string{"-protocol_whitelist", "http,https,tcp,tls", "-user_agent", model.UserAgent()}
	}
	prepare, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	// 代理后的 IDX 和 SUB 可能各有签名地址，先将已配对的远程文件交给同一个本地解码器。
	if remote && track.CompanionURL != "" {
		index, data := filepath.Join(dir, "source.idx"), filepath.Join(dir, "source.sub")
		if err := writeVobSubPart(prepare, input, index); err != nil {
			return nil, err
		}
		if err := writeVobSubPart(prepare, track.CompanionURL, data); err != nil {
			return nil, err
		}
		input, inputArgs = index, []string{"-protocol_whitelist", "file"}
	}
	args := append([]string{"-nostdin", "-v", "error", "-y", "-copyts"}, inputArgs...)
	args = append(args, "-i", input, "-filter_complex", "[0:s:0]format=rgba[caption]",
		"-map", "[caption]", "-c:v", "png", "-compression_level", "1",
		"-fps_mode", "passthrough", "-enc_time_base", "1:1000", "-frame_pts", "1",
		filepath.Join(dir, "frame-%d.png"))
	if err := exec.CommandContext(prepare, bin, args...).Run(); err != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if errors.Is(prepare.Err(), context.DeadlineExceeded) {
			return nil, errors.New("图形字幕准备超时")
		}
		return nil, errors.New("无法解码图形字幕")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	frames, err := listBitmapFrames(dir)
	if err != nil || len(frames) == 0 {
		return nil, errors.New("图形字幕未生成可播放的画面")
	}
	ready = true
	return &bitmapSubtitle{dir: dir, frames: frames}, nil
}

// openGrowingBitmapSubtitle 为流式 MKV 增量抽取的 .mks 图形字幕启动后台按需解码，不阻塞起播与选轨。
func openGrowingBitmapSubtitle(ctx context.Context, track model.SubtitleTrack, cacheDir string, liveDone <-chan struct{}, sourceStart float64) (*bitmapSubtitle, error) {
	bin := findMKVTool("ffmpeg")
	if bin == "" {
		return nil, errors.New("图形字幕需要 FFmpeg")
	}
	source := subtitleSource(track)
	dir, err := os.MkdirTemp(cacheDir, "avplayer-bitmap-live-")
	if err != nil {
		return nil, errors.New("无法创建图形字幕缓存")
	}
	watchCtx, cancel := context.WithCancel(ctx)
	sub := &bitmapSubtitle{dir: dir, cancel: cancel}
	offsetMs := int64(math.Round(sourceStart * 1000))

	decodeAvailable := func(lastDecodedSec float64) float64 {
		info, err := os.Stat(source)
		if err != nil || info.Size() == 0 {
			return lastDecodedSec
		}
		decCtx, decCancel := context.WithTimeout(watchCtx, 10*time.Second)
		defer decCancel()
		args := []string{"-nostdin", "-v", "error", "-y", "-copyts"}
		if lastDecodedSec > 2.0 {
			args = append(args, "-ss", strconv.FormatFloat(lastDecodedSec-1.5, 'f', 3, 64))
		}
		args = append(args, "-protocol_whitelist", "file", "-i", source,
			"-filter_complex", "[0:s:0]format=rgba[caption]",
			"-map", "[caption]", "-c:v", "png", "-compression_level", "1",
			"-fps_mode", "passthrough", "-enc_time_base", "1:1000", "-frame_pts", "1",
			filepath.Join(dir, "frame-%d.png"))
		_ = exec.CommandContext(decCtx, bin, args...).Run()
		if watchCtx.Err() != nil {
			return lastDecodedSec
		}
		frames, lErr := listBitmapFrames(dir)
		if lErr != nil || len(frames) == 0 {
			return lastDecodedSec
		}
		maxRawMs := frames[len(frames)-1].ms
		if offsetMs > 0 {
			for i := range frames {
				frames[i].ms = max(0, frames[i].ms-offsetMs)
			}
		}
		sub.mu.Lock()
		sub.frames = frames
		sub.rev++
		sub.mu.Unlock()
		return float64(maxRawMs) / 1000.0
	}

	go func() {
		ticker := time.NewTicker(600 * time.Millisecond)
		defer ticker.Stop()
		var lastSize int64
		var lastSec float64
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-liveDone:
				decodeAvailable(lastSec)
				return
			case <-ticker.C:
				if info, err := os.Stat(source); err == nil && info.Size() > lastSize {
					lastSize = info.Size()
					lastSec = decodeAvailable(lastSec)
				}
			}
		}
	}()
	return sub, nil
}

// writeVobSubPart 通过现有网络策略取回一个配对文件，避免把签名地址写入错误消息。
func writeVobSubPart(ctx context.Context, source, output string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return errors.New("VobSub 配对字幕地址无效")
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := netproxy.SharedHTTPClient(false, 0).Do(req)
	if err != nil {
		return errors.New("无法下载 VobSub 配对字幕")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 VobSub 配对字幕失败（HTTP %d）", resp.StatusCode)
	}
	tmp, err := os.OpenFile(output, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return errors.New("无法创建 VobSub 配对缓存")
	}
	const limit = 64 << 20
	n, copyErr := io.Copy(tmp, io.LimitReader(resp.Body, limit+1))
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil || n <= 0 || n > limit {
		return errors.New("无法缓存 VobSub 配对字幕或文件过大")
	}
	return nil
}

// listBitmapFrames 读取 FFmpeg 输出文件中的毫秒时间戳并排序。
func listBitmapFrames(dir string) ([]bitmapSubtitleFrame, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	frames := make([]bitmapSubtitleFrame, 0, len(files))
	for _, file := range files {
		if !file.Type().IsRegular() || !strings.HasPrefix(file.Name(), "frame-") || filepath.Ext(file.Name()) != ".png" {
			continue
		}
		num := strings.TrimSuffix(strings.TrimPrefix(file.Name(), "frame-"), ".png")
		ms, err := strconv.ParseInt(num, 10, 64)
		if err == nil {
			frames = append(frames, bitmapSubtitleFrame{ms: ms, file: filepath.Join(dir, file.Name())})
		}
	}
	sort.Slice(frames, func(i, j int) bool { return frames[i].ms < frames[j].ms })
	return frames, nil
}

// close 停止后台增量解码并清理独立字幕缓存，避免切轨时在磁盘积累历史图形帧。
func (s *bitmapSubtitle) close() {
	if s != nil {
		if s.cancel != nil {
			s.cancel()
		}
		_ = os.RemoveAll(s.dir)
	}
}

// checkBitmapTrack 为已声明的位图字幕选择可用路径，文件名缺失时仍可由 FFmpeg 探测。
func checkBitmapTrack(sub model.SubtitleTrack) error {
	if !isBitmapSubtitle(nativeSubtitleFormat(sub)) {
		return fmt.Errorf("%w：字幕格式需要 libmpv", errAVPlayerUnsupported)
	}
	if findMKVTool("ffmpeg") == "" {
		return fmt.Errorf("%w：图形字幕需要 FFmpeg", errAVPlayerUnsupported)
	}
	return nil
}
