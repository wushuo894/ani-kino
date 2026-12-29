package player

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	mkvFontCacheMaxBytes   int64 = 512 << 20        // 共享字体缓存总配额上限 512 MiB
	mkvFontCacheLowBytes   int64 = 400 << 20        // 触发淘汰后裁剪至 400 MiB，避免临界抖动
	mkvFontCacheMaxAge           = 7 * 24 * time.Hour // 超过 7 天未访问的共享字体目录自动过期
	mkvLiveDefaultMaxBytes int64 = 1536 << 20       // 单次长播 HLS 分片目录默认磁盘上限 1.5 GiB
	mkvLiveLowDiskMaxBytes int64 = 512 << 20        // 磁盘剩余空间低于阈值时收紧至 512 MiB
	mkvLiveLowDiskGuard    int64 = 4 << 30          // 磁盘剩余可用空间 < 4 GiB 视为低空间
	mkvLiveKeepBehindSec         = 90.0             // 滑窗回收时至少保留当前播放位置前 90 秒供瞬时回退
)

var staleTempDirPrefixes = []string{
	"avplayer-mkv-",
	"avplayer-bitmap-",
}

// cleanStaleMKVTempDirs 在应用启动时清理上次异常退出残留的孤立临时转封装与位图字幕目录，并执行一次字体配额裁剪。
func cleanStaleMKVTempDirs(cacheDir string) {
	if strings.TrimSpace(cacheDir) == "" {
		return
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		for _, prefix := range staleTempDirPrefixes {
			if strings.HasPrefix(name, prefix) {
				_ = os.RemoveAll(filepath.Join(cacheDir, name))
				break
			}
		}
	}
	pruneMKVFontCache(cacheDir, mkvFontCacheMaxBytes, mkvFontCacheMaxAge, time.Now())
}

// touchMKVFontDir 刷新共享字体目录的修改时间以维护 LRU 顺序。
func touchMKVFontDir(fontDir string) {
	if strings.TrimSpace(fontDir) == "" {
		return
	}
	now := time.Now()
	_ = os.Chtimes(fontDir, now, now)
}

type fontDirStat struct {
	path    string
	size    int64
	modTime time.Time
}

func dirTotalBytes(dir string) int64 {
	var total int64
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	for _, e := range entries {
		if e.IsDir() {
			total += dirTotalBytes(filepath.Join(dir, e.Name()))
			continue
		}
		if info, iErr := e.Info(); iErr == nil && info.Size() > 0 {
			total += info.Size()
		}
	}
	return total
}

// pruneMKVFontCache 清理过期共享字体目录，并在总占用超标时按最久未访问顺序淘汰。
func pruneMKVFontCache(cacheDir string, maxBytes int64, maxAge time.Duration, now time.Time) {
	if strings.TrimSpace(cacheDir) == "" {
		return
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	var kept []fontDirStat
	var total int64
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "mkv-fonts-") {
			continue
		}
		full := filepath.Join(cacheDir, entry.Name())
		info, iErr := entry.Info()
		if iErr != nil {
			continue
		}
		if maxAge > 0 && now.Sub(info.ModTime()) > maxAge {
			_ = os.RemoveAll(full)
			continue
		}
		sz := dirTotalBytes(full)
		kept = append(kept, fontDirStat{path: full, size: sz, modTime: info.ModTime()})
		total += sz
	}
	if maxBytes <= 0 || total <= maxBytes {
		return
	}
	sort.Slice(kept, func(i, j int) bool {
		return kept[i].modTime.Before(kept[j].modTime)
	})
	targetLow := min(maxBytes, mkvFontCacheLowBytes)
	if maxBytes < mkvFontCacheMaxBytes {
		targetLow = int64(float64(maxBytes) * 0.8)
	}
	for _, item := range kept {
		if total <= targetLow {
			break
		}
		if err := os.RemoveAll(item.path); err == nil {
			total -= item.size
		}
	}
}

// ClearMediaTempCache 清空非活跃会话下的共享 MKV 字体缓存与进度条预览帧缓存（供设置页一键清理调用）。
func (m *Manager) ClearMediaTempCache() {
	if m == nil || strings.TrimSpace(m.cacheDir) == "" {
		return
	}
	m.mu.Lock()
	busy := m.activeNative != nil || m.activeCtx != 0 || m.playing
	cacheDir := m.cacheDir
	m.mu.Unlock()
	if busy {
		return
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, "mkv-fonts-") || name == "seek-thumbs" ||
			strings.HasPrefix(name, "avplayer-mkv-") || strings.HasPrefix(name, "avplayer-bitmap-") {
			_ = os.RemoveAll(filepath.Join(cacheDir, name))
		}
	}
}

type hlsSegmentSpan struct {
	name     string
	startSec float64
	endSec   float64
	size     int64
}

// parseHLSPlaylistSegments 解析 HLS Event 清单中各分片的文件名与源时间轴起止秒数。
func parseHLSPlaylistSegments(playlistPath string, origin float64) ([]hlsSegmentSpan, error) {
	raw, err := os.ReadFile(playlistPath)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(playlistPath)
	var spans []hlsSegmentSpan
	cursor := origin
	var pendingDur float64 = -1
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if value, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			field, _, _ := strings.Cut(value, ",")
			if sec, pErr := strconv.ParseFloat(field, 64); pErr == nil && sec > 0 {
				pendingDur = sec
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		if pendingDur > 0 {
			var sz int64
			if info, sErr := os.Stat(filepath.Join(dir, line)); sErr == nil {
				sz = info.Size()
			}
			spans = append(spans, hlsSegmentSpan{
				name:     line,
				startSec: cursor,
				endSec:   cursor + pendingDur,
				size:     sz,
			})
			cursor += pendingDur
			pendingDur = -1
		}
	}
	return spans, nil
}

// trimLiveHLSSegments 在分片目录超过磁盘预算时，回收当前播放位置 keepBehindSec 之前的早期已播分片，
// 并返回被回收分片覆盖到的最大源时间轴位置（供 seekable 判断是否需要触发同内核重定位）。
func trimLiveHLSSegments(playlistPath string, origin, currentPos, prevEvictedUntil, keepBehindSec float64, maxBytes int64) float64 {
	if maxBytes <= 0 || currentPos <= origin+keepBehindSec {
		return prevEvictedUntil
	}
	spans, err := parseHLSPlaylistSegments(playlistPath, origin)
	if err != nil || len(spans) == 0 {
		return prevEvictedUntil
	}
	var totalBytes int64
	for _, sp := range spans {
		totalBytes += sp.size
	}
	if totalBytes <= maxBytes {
		return prevEvictedUntil
	}
	targetBytes := int64(float64(maxBytes) * 0.8)
	safeBefore := currentPos - keepBehindSec
	dir := filepath.Dir(playlistPath)
	evictedUntil := prevEvictedUntil
	for _, sp := range spans {
		if totalBytes <= targetBytes {
			break
		}
		if sp.size <= 0 {
			continue
		}
		if sp.endSec > safeBefore {
			break
		}
		if err := os.Remove(filepath.Join(dir, sp.name)); err == nil || os.IsNotExist(err) {
			totalBytes -= sp.size
			if sp.endSec > evictedUntil {
				evictedUntil = sp.endSec
			}
		}
	}
	// 多音轨变体组模式下同步回收同时间窗口之前的独立音频分片
	if evictedUntil > prevEvictedUntil {
		if entries, rErr := os.ReadDir(dir); rErr == nil {
			for _, entry := range entries {
				name := entry.Name()
				if !strings.HasPrefix(name, "stream-aud") || filepath.Ext(name) != ".m3u8" {
					continue
				}
				audSpans, aErr := parseHLSPlaylistSegments(filepath.Join(dir, name), origin)
				if aErr != nil {
					continue
				}
				for _, asp := range audSpans {
					if asp.endSec <= evictedUntil {
						_ = os.Remove(filepath.Join(dir, asp.name))
					}
				}
			}
		}
	}
	return evictedUntil
}
