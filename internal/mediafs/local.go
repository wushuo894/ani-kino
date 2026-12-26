package mediafs

import (
	"context"
	"os"
	"path/filepath"
)

// LocalFS 基于本机操作系统的默认文件系统实现。
type LocalFS struct{}

func NewLocal() *LocalFS {
	return &LocalFS{}
}

func (l *LocalFS) Scheme() string { return "local" }

func (l *LocalFS) Stat(_ context.Context, p string) (Entry, error) {
	info, err := os.Stat(p)
	if err != nil {
		return Entry{}, err
	}
	return Entry{
		Name:    info.Name(),
		Path:    filepath.Clean(p),
		IsDir:   info.IsDir(),
		Size:    info.Size(),
		ModTime: info.ModTime(),
	}, nil
}

func (l *LocalFS) ReadDir(_ context.Context, dir string) ([]Entry, error) {
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(items))
	for _, d := range items {
		full := filepath.Join(dir, d.Name())
		var size int64
		var modTime = Entry{}.ModTime
		if info, err := d.Info(); err == nil {
			size = info.Size()
			modTime = info.ModTime()
		}
		out = append(out, Entry{
			Name:    d.Name(),
			Path:    full,
			IsDir:   d.IsDir(),
			Size:    size,
			ModTime: modTime,
		})
	}
	return out, nil
}

func (l *LocalFS) ReadFile(_ context.Context, p string) ([]byte, error) {
	return os.ReadFile(p)
}

func (l *LocalFS) WriteFile(_ context.Context, p string, data []byte) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".anikino-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

func (l *LocalFS) Remove(_ context.Context, p string) error {
	return os.Remove(p)
}

func (l *LocalFS) Join(elem ...string) string { return filepath.Join(elem...) }
func (l *LocalFS) Dir(p string) string        { return filepath.Dir(p) }
func (l *LocalFS) Base(p string) string       { return filepath.Base(p) }
func (l *LocalFS) Clean(p string) string      { return filepath.Clean(p) }
