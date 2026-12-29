package player

import (
	"math"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	avSpeedBucketMs = 100
	avSpeedBuckets  = 30 // 30 * 100ms = 3 秒滑动窗口，兼顾脉冲更新平滑度与实时响应
	avSpeedWindow   = time.Duration(avSpeedBucketMs*avSpeedBuckets) * time.Millisecond
)

type avSpeedBucket struct {
	slot  int64
	bytes int64
}

// avByteRateMeter 根据单调递增的累计字节数（如 AVPlayerItemAccessLog 或 FFmpeg progress）
// 按时间分桶计算平滑网速（bytes/s），避免批量记账造成瞬时突刺。
type avByteRateMeter struct {
	mu          sync.Mutex
	buckets     [avSpeedBuckets]avSpeedBucket
	initialized bool
	lastTotal   int64
	firstAt     time.Time
	lastAt      time.Time
}

// Reset 记录流开始加载的时间，用于首个批量字节到达时计算合理的初始窗口。
func (m *avByteRateMeter) Reset(now time.Time) {
	m.mu.Lock()
	m.buckets = [avSpeedBuckets]avSpeedBucket{}
	m.initialized = false
	m.lastTotal = 0
	m.firstAt = now
	m.lastAt = time.Time{}
	m.mu.Unlock()
}

// UpdateTotal 写入最新的累计传输字节数，并返回当前滑动窗口速率（bytes/s）。
func (m *avByteRateMeter) UpdateTotal(now time.Time, totalBytes int64) int64 {
	if totalBytes < 0 {
		totalBytes = 0
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var delta int64
	if !m.initialized {
		m.initialized = true
		m.lastTotal = totalBytes
		if m.firstAt.IsZero() {
			m.firstAt = now
		}
		delta = totalBytes
	} else if totalBytes < m.lastTotal {
		// 日志重置或重建时清空旧状态，避免产生负数或虚假跳变。
		m.buckets = [avSpeedBuckets]avSpeedBucket{}
		m.lastTotal = totalBytes
		m.firstAt = now
		m.lastAt = time.Time{}
		delta = totalBytes
	} else if totalBytes > m.lastTotal {
		delta = totalBytes - m.lastTotal
		m.lastTotal = totalBytes
	}

	if delta > 0 {
		if m.firstAt.IsZero() || (!m.lastAt.IsZero() && now.Sub(m.lastAt) >= avSpeedWindow) {
			m.firstAt = now
		}
		slot := now.UnixMilli() / avSpeedBucketMs
		idx := int(slot % avSpeedBuckets)
		if idx < 0 {
			idx += avSpeedBuckets
		}
		if m.buckets[idx].slot != slot {
			m.buckets[idx] = avSpeedBucket{slot: slot, bytes: delta}
		} else {
			m.buckets[idx].bytes += delta
		}
		m.lastAt = now
	}

	return m.speedLocked(now)
}

// SpeedBytes 返回当前时刻的滑动窗口速率（bytes/s），不写入新数据。
func (m *avByteRateMeter) SpeedBytes(now time.Time) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.speedLocked(now)
}

func (m *avByteRateMeter) speedLocked(now time.Time) int64 {
	nowSlot := now.UnixMilli() / avSpeedBucketMs
	minSlot := nowSlot - avSpeedBuckets + 1

	var windowBytes int64
	for _, b := range m.buckets {
		if b.slot >= minSlot && b.slot <= nowSlot && b.bytes > 0 {
			windowBytes += b.bytes
		}
	}
	if windowBytes <= 0 {
		return 0
	}
	elapsed := now.Sub(m.firstAt).Seconds()
	denom := math.Min(avSpeedWindow.Seconds(), math.Max(1.0, elapsed))
	return int64(float64(windowBytes) / denom)
}

// isLoopbackStreamURL 判断地址是否指向本机回环流服务，避免把本机内存/磁盘回环速率误报为网速。
func isLoopbackStreamURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}
