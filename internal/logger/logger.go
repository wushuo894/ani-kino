package logger

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxLogFileBytes = 20 << 20
	historyDays     = 7
	logDateLayout   = "2006-01-02"
)

// RotatingWriter 按日期和大小轮转，每天仅保留最近一次备份。
type RotatingWriter struct {
	mu     sync.Mutex
	file   *os.File
	path   string
	size   int64
	limit  int64
	closed bool
	day    time.Time
	now    func() time.Time
}

// OpenRotatingWriter 打开受大小限制的日志，供应用和 libmpv 共用。
func OpenRotatingWriter(path string) (*RotatingWriter, error) {
	return openRotatingWriter(path, maxLogFileBytes)
}

func openRotatingWriter(path string, limit int64) (*RotatingWriter, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	now := time.Now()
	if err := cleanLogHistory(path, now); err != nil {
		return nil, err
	}
	if err := migrateLegacyBackup(path); err != nil {
		return nil, err
	}
	if err := trimLegacyLog(path, limit); err != nil {
		return nil, err
	}
	w := &RotatingWriter{path: path, limit: limit, now: time.Now}
	if err := w.openLocked(); err != nil {
		return nil, err
	}
	return w, nil
}

// dayOf 统一使用 UTC 日期，使轮转和过期规则不受本地时区切换影响。
func dayOf(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// cleanLogHistory 只清除指定日志的过期备份，保留目录中的其他诊断文件。
func cleanLogHistory(path string, now time.Time) error {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	oldest := dayOf(now).AddDate(0, 0, 1-historyDays)
	prefix := filepath.Base(path) + "."
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		date, err := time.Parse(logDateLayout, suffix)
		if suffix == "1" {
			info, err := entry.Info()
			if err != nil {
				continue
			}
			date = dayOf(info.ModTime())
		} else if err != nil {
			continue
		}
		if date.Before(oldest) {
			if err := os.Remove(filepath.Join(filepath.Dir(path), entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// migrateLegacyBackup 用旧备份的日期归档，已有当日备份时保留较新的一个。
func migrateLegacyBackup(path string) error {
	old := path + ".1"
	info, err := os.Stat(old)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	archive := path + "." + dayOf(info.ModTime()).Format(logDateLayout)
	if existing, err := os.Stat(archive); err == nil && !existing.ModTime().Before(info.ModTime()) {
		return os.Remove(old)
	}
	if err := trimLegacyLog(old, maxLogFileBytes); err != nil {
		return err
	}
	return os.Rename(old, archive)
}

// trimLegacyLog 只读取需要保留的尾部，避免加载整份旧日志。
func trimLegacyLog(path string, limit int64) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() <= limit {
		return nil
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	tail := make([]byte, limit)
	if _, err := file.ReadAt(tail, info.Size()-limit); err != nil {
		return err
	}
	if _, err := file.WriteAt(tail, 0); err != nil {
		return err
	}
	if err := file.Truncate(limit); err != nil {
		return err
	}
	// 兼容旧日志时保留原日期，裁剪不延长有效期。
	return os.Chtimes(path, info.ModTime(), info.ModTime())
}

func (w *RotatingWriter) openLocked() error {
	file, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return err
	}
	w.file, w.size, w.day = file, info.Size(), dayOf(info.ModTime())
	return nil
}

// rotateLocked 关闭当前文件后再重命名，兼容 Windows 上文件句柄的限制。
func (w *RotatingWriter) rotateLocked(today time.Time) error {
	err := w.file.Close()
	w.file = nil
	if err != nil {
		return err
	}
	if w.day.Before(today.AddDate(0, 0, 1-historyDays)) {
		err = os.Remove(w.path)
	} else {
		err = os.Rename(w.path, w.path+"."+w.day.Format(logDateLayout))
	}
	if err != nil {
		return err
	}
	return w.openLocked()
}

// Write 先检查剩余容量。超长单条消息只保留尾部，文件写入失败时不会突破上限。
func (w *RotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	if w.file == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	originalLen := len(p)
	if int64(len(p)) > w.limit {
		p = p[int64(len(p))-w.limit:]
	}
	today := dayOf(w.now())
	if w.size > 0 && (!today.Equal(w.day) || w.size+int64(len(p)) > w.limit) {
		if err := w.rotateLocked(today); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	if n > 0 {
		w.day = today
	}
	if err != nil {
		return n, err
	}
	return originalLen, nil
}

// Close 停止写入并关闭文件描述符。
func (w *RotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

// FileLogger 将应用日志持久化，同时尽力写到 stderr。
type FileLogger struct {
	writer       *RotatingWriter
	stopCleaning chan struct{}
	closeOnce    sync.Once
}

// Write 即使其中一个日志目的地不可用，也尝试写入另一个。
func (l *FileLogger) Write(p []byte) (int, error) {
	n, err := l.writer.Write(p)
	_, _ = os.Stderr.Write(p)
	return n, err
}

// Init 初始化应用文件日志并接管标准库 log 默认输出。
func Init(logDir string) (*FileLogger, error) {
	logPath := filepath.Join(logDir, "anikino.log")
	writer, err := OpenRotatingWriter(logPath)
	if err != nil {
		return nil, err
	}
	fl := &FileLogger{writer: writer, stopCleaning: make(chan struct{})}
	go fl.cleanHistory(logDir)
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.SetOutput(fl)
	log.Printf("[AniKino] 日志初始化完成：%s", logPath)
	return fl, nil
}

// cleanHistory 在启动和跨日时清理两种日志的备份，即使当天没有播放也会清理 mpv 历史。
func (l *FileLogger) cleanHistory(logDir string) {
	for {
		now := time.Now()
		for _, name := range []string{"anikino.log", "mpv.log"} {
			path := filepath.Join(logDir, name)
			if err := cleanLogHistory(path, now); err != nil {
				log.Printf("[AniKino] 清理历史日志失败：%v", err)
			}
		}
		nextDay := dayOf(now).AddDate(0, 0, 1)
		timer := time.NewTimer(time.Until(nextDay))
		select {
		case <-timer.C:
		case <-l.stopCleaning:
			timer.Stop()
			return
		}
	}
}

// Close 恢复默认日志输出并关闭应用日志文件。
func (l *FileLogger) Close() error {
	if l == nil {
		return nil
	}
	l.closeOnce.Do(func() { close(l.stopCleaning) })
	log.SetOutput(os.Stderr)
	return l.writer.Close()
}

var _ io.WriteCloser = (*RotatingWriter)(nil)
