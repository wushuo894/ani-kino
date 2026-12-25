package logger

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
)

const maxLogFileBytes = 5 << 20 // 5MB 单文件轮转

// FileLogger 负责将应用日志同时输出到标准错误与用户日志目录下的 anikino.log。
type FileLogger struct {
	mu   sync.Mutex
	file *os.File
	path string
}

// Init 初始化应用文件日志并接管标准库 log 默认输出。
func Init(logDir string) (*FileLogger, error) {
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return nil, err
	}
	logPath := filepath.Join(logDir, "anikino.log")
	if info, err := os.Stat(logPath); err == nil && info.Size() >= maxLogFileBytes {
		_ = os.Rename(logPath, logPath+".1")
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	fl := &FileLogger{
		file: f,
		path: logPath,
	}
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	log.Printf("[AniKino] 日志初始化完成：%s", logPath)
	return fl, nil
}

// Close 刷新并关闭日志文件句柄。
func (l *FileLogger) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	log.SetOutput(os.Stderr)
	err := l.file.Close()
	l.file = nil
	return err
}
