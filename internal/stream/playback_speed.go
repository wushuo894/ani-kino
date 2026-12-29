package stream

import (
	"io"
	"math"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const (
	playbackSpeedBucketMs = 100
	playbackSpeedBuckets  = 20 // 20 * 100ms = 2 秒滑动窗口
	playbackSpeedWindow   = time.Duration(playbackSpeedBucketMs*playbackSpeedBuckets) * time.Millisecond
)

type speedBucket struct {
	slot  int64
	bytes int64
}

// playbackSpeedMeter 按写入时刻分桶统计播放通道真实回源网速（bytes/s），
// 通过最小 1 秒分母消除起播首块和并发分片的瞬时尖峰。
type playbackSpeedMeter struct {
	total atomic.Int64

	mu      sync.Mutex
	buckets [playbackSpeedBuckets]speedBucket
	firstAt time.Time
	lastAt  time.Time
}

func (m *playbackSpeedMeter) Add(n int64) {
	m.AddAt(time.Now(), n)
}

func (m *playbackSpeedMeter) AddAt(now time.Time, n int64) {
	if n <= 0 {
		return
	}
	m.total.Add(n)

	slot := now.UnixMilli() / playbackSpeedBucketMs
	idx := int(slot % playbackSpeedBuckets)
	if idx < 0 {
		idx += playbackSpeedBuckets
	}

	m.mu.Lock()
	if m.firstAt.IsZero() || (!m.lastAt.IsZero() && now.Sub(m.lastAt) >= playbackSpeedWindow) {
		m.firstAt = now
	}
	if m.buckets[idx].slot != slot {
		m.buckets[idx] = speedBucket{slot: slot, bytes: n}
	} else {
		m.buckets[idx].bytes += n
	}
	m.lastAt = now
	m.mu.Unlock()
}

func (m *playbackSpeedMeter) SpeedBytes(now time.Time) int64 {
	nowSlot := now.UnixMilli() / playbackSpeedBucketMs
	minSlot := nowSlot - playbackSpeedBuckets + 1

	m.mu.Lock()
	var windowBytes int64
	for _, b := range m.buckets {
		if b.slot >= minSlot && b.slot <= nowSlot && b.bytes > 0 {
			windowBytes += b.bytes
		}
	}
	firstAt := m.firstAt
	m.mu.Unlock()

	if windowBytes <= 0 {
		return 0
	}
	elapsed := now.Sub(firstAt).Seconds()
	denom := math.Min(playbackSpeedWindow.Seconds(), math.Max(1.0, elapsed))
	return int64(float64(windowBytes) / denom)
}

type countingReader struct {
	r     io.Reader
	onAdd func(int64)
}

func (c countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 && c.onAdd != nil {
		c.onAdd(int64(n))
	}
	return n, err
}

type countingResponseWriter struct {
	http.ResponseWriter
	onAdd func(int64)
}

func (w *countingResponseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if n > 0 && w.onAdd != nil {
		w.onAdd(int64(n))
	}
	return n, err
}

func (w *countingResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (s *Server) recordPlaybackBytes(n int64) {
	s.playbackSpeed.Add(n)
}

// PlaybackSpeedBytes 返回本地流服务当前播放通道的实时回源网速（bytes/s）。
func (s *Server) PlaybackSpeedBytes() int64 {
	return s.playbackSpeed.SpeedBytes(time.Now())
}
