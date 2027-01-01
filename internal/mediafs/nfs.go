package mediafs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vmware/go-nfs-client/nfs"
	"github.com/vmware/go-nfs-client/nfs/rpc"

	"github.com/wushuo894/ani-kino/internal/model"
)

// NFSFS 基于纯 Go go-nfs-client 实现的 NFSv3 远程文件系统（零 CGO，需服务端开启 NFSv3 与非特权端口 insecure）。
type NFSFS struct {
	sourceID    string
	host        string
	exportPath  string
	reqInterval time.Duration

	mu      sync.Mutex
	mount   *nfs.Mount
	target  *nfs.Target
	lastReq time.Time
}

// NewNFS 根据播放源配置构造 NFSv3 文件系统实例（支持 nfs://192.168.1.2/volume1/video 或 192.168.1.2:/volume1/video）。
func NewNFS(src model.MediaSource) (*NFSFS, error) {
	host, exportPath, err := parseNFSAddress(src.URL)
	if err != nil {
		return nil, err
	}
	var interval time.Duration
	if src.ScrapeDelayMs > 0 {
		d := src.ScrapeDelayMs
		if d > 30000 {
			d = 30000
		}
		interval = time.Duration(d) * time.Millisecond
	}
	return &NFSFS{
		sourceID:    src.ID,
		host:        host,
		exportPath:  exportPath,
		reqInterval: interval,
	}, nil
}

func parseNFSAddress(raw string) (host, exportPath string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", errors.New("NFS 服务器地址不能为空")
	}
	// 兼容传统 mount 写法：192.168.1.2:/volume1/video
	if !strings.Contains(s, "://") {
		if idx := strings.IndexByte(s, ':'); idx > 0 && idx+1 < len(s) && s[idx+1] == '/' {
			host = strings.TrimSpace(s[:idx])
			exportPath = CleanRemoteRelPath(s[idx+1:])
			return host, exportPath, nil
		}
		s = "nfs://" + s
	}
	u, parseErr := url.Parse(s)
	if parseErr != nil || u.Hostname() == "" {
		return "", "", fmt.Errorf("无效的 NFS 地址：%s", raw)
	}
	exportPath = CleanRemoteRelPath(u.Path)
	return u.Hostname(), exportPath, nil
}

func (n *NFSFS) Scheme() string { return model.SourceNFS }

func (n *NFSFS) Close() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.resetLocked()
	return nil
}

func (n *NFSFS) resetLocked() {
	if n.target != nil {
		n.target.Close()
		n.target = nil
	}
	if n.mount != nil {
		_ = n.mount.Unmount()
		n.mount.Close()
		n.mount = nil
	}
}

func (n *NFSFS) ensureTargetLocked() (*nfs.Target, error) {
	if n.target != nil {
		return n.target, nil
	}
	m, err := nfs.DialMount(n.host)
	if err != nil {
		return nil, fmt.Errorf("连接 NFS 服务器失败（%s）：%w", n.host, err)
	}
	hn, _ := os.Hostname()
	if hn == "" {
		hn = "anikino"
	}
	auth := rpc.NewAuthUnix(hn, 0, 0).Auth()
	v, err := m.Mount(n.exportPath, auth)
	if err != nil {
		m.Close()
		return nil, fmt.Errorf("挂载 NFS 导出目录「%s」失败（请确认服务端已开启 NFSv3 与非特权端口 insecure）：%w", n.exportPath, err)
	}
	n.mount = m
	n.target = v
	return v, nil
}

func (n *NFSFS) throttle(ctx context.Context) error {
	if n.reqInterval <= 0 {
		return ctx.Err()
	}
	n.mu.Lock()
	now := time.Now()
	var wait time.Duration
	if !n.lastReq.IsZero() {
		next := n.lastReq.Add(n.reqInterval)
		if next.After(now) {
			wait = next.Sub(now)
			n.lastReq = next
		} else {
			n.lastReq = now
		}
	} else {
		n.lastReq = now
	}
	n.mu.Unlock()
	if wait <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (n *NFSFS) extractRelPath(p string) string {
	if _, _, rel, ok := ParseRemotePath(p); ok {
		return rel
	}
	return CleanRemoteRelPath(p)
}

func (n *NFSFS) formatPath(rel string) string {
	if n.sourceID == "" {
		return CleanRemoteRelPath(rel)
	}
	return FormatRemotePath(model.SourceNFS, n.sourceID, rel)
}

func (n *NFSFS) nfsInnerPath(p string) string {
	rel := strings.TrimPrefix(n.extractRelPath(p), "/")
	if rel == "" {
		return "."
	}
	return rel
}

// TestConnection 校验 NFSv3 挂载与根目录读取权限。
func (n *NFSFS) TestConnection(_ context.Context) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	v, err := n.ensureTargetLocked()
	if err != nil {
		return err
	}
	_, err = v.ReadDirPlus(".")
	return err
}

func (n *NFSFS) Stat(_ context.Context, p string) (Entry, error) {
	inner := n.nfsInnerPath(p)
	if inner == "." {
		return Entry{Name: "/", Path: n.formatPath("/"), IsDir: true}, nil
	}
	var fi os.FileInfo
	err := n.withRetry(func(v *nfs.Target) error {
		var lErr error
		fi, _, lErr = v.Lookup(inner)
		return lErr
	})
	if err != nil {
		if os.IsNotExist(err) {
			return Entry{}, osErrNotExist(p)
		}
		return Entry{}, err
	}
	return Entry{
		Name:    fi.Name(),
		Path:    n.formatPath("/" + inner),
		IsDir:   fi.IsDir(),
		Size:    fi.Size(),
		ModTime: fi.ModTime(),
	}, nil
}

func (n *NFSFS) ReadDir(ctx context.Context, dir string) ([]Entry, error) {
	if err := n.throttle(ctx); err != nil {
		return nil, err
	}
	inner := n.nfsInnerPath(dir)
	var list []*nfs.EntryPlus
	err := n.withRetry(func(v *nfs.Target) error {
		var rErr error
		list, rErr = v.ReadDirPlus(inner)
		return rErr
	})
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(list))
	for _, e := range list {
		name := e.Name()
		if name == "" || name == "." || name == ".." {
			continue
		}
		rel := "/" + name
		if inner != "." {
			rel = "/" + inner + "/" + name
		}
		out = append(out, Entry{
			Name:    name,
			Path:    n.formatPath(rel),
			IsDir:   e.IsDir(),
			Size:    e.Size(),
			ModTime: e.ModTime(),
		})
	}
	return out, nil
}

func (n *NFSFS) ListSubDirs(ctx context.Context, dir string) ([]Entry, error) {
	entries, err := n.ReadDir(ctx, dir)
	if err != nil {
		return nil, err
	}
	dirs := make([]Entry, 0)
	for _, e := range entries {
		if e.IsDir {
			dirs = append(dirs, e)
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
	return dirs, nil
}

// ReadFile 按媒体附属文件的通用上限读取。
func (n *NFSFS) ReadFile(ctx context.Context, p string) ([]byte, error) {
	return n.ReadFilePrefix(ctx, p, maxReadFileBytes)
}

// ReadFilePrefix 在读取流时限制字节数，不依赖目录清单中的文件大小。
func (n *NFSFS) ReadFilePrefix(ctx context.Context, p string, limit int64) ([]byte, error) {
	limit = min(limit, maxReadFileBytes)
	if err := n.throttle(ctx); err != nil {
		return nil, err
	}
	inner := n.nfsInnerPath(p)
	if inner == "." {
		return nil, osErrNotExist(p)
	}
	var data []byte
	err := n.withRetry(func(v *nfs.Target) error {
		f, oErr := v.Open(inner)
		if oErr != nil {
			return oErr
		}
		defer f.Close()
		var rErr error
		data, rErr = io.ReadAll(io.LimitReader(f, limit))
		return rErr
	})
	if err != nil {
		if os.IsNotExist(err) {
			return nil, osErrNotExist(p)
		}
		return nil, err
	}
	return data, nil
}

// OpenSeekable 打开一个独立 NFSv3 挂载上的可 Seek 文件流，供本地流服务 http.ServeContent 转发给播放器。
func (n *NFSFS) OpenSeekable(_ context.Context, p string) (io.ReadSeekCloser, string, time.Time, error) {
	inner := n.nfsInnerPath(p)
	if inner == "." {
		return nil, "", time.Time{}, osErrNotExist(p)
	}
	m, err := nfs.DialMount(n.host)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	hn, _ := os.Hostname()
	if hn == "" {
		hn = "anikino"
	}
	v, err := m.Mount(n.exportPath, rpc.NewAuthUnix(hn, 0, 0).Auth())
	if err != nil {
		m.Close()
		return nil, "", time.Time{}, err
	}
	fi, _, err := v.Lookup(inner)
	if err != nil || fi.IsDir() {
		v.Close()
		_ = m.Unmount()
		m.Close()
		return nil, "", time.Time{}, osErrNotExist(p)
	}
	f, err := v.Open(inner)
	if err != nil {
		v.Close()
		_ = m.Unmount()
		m.Close()
		return nil, "", time.Time{}, err
	}
	return &nfsStreamFile{file: f, target: v, mount: m}, fi.Name(), fi.ModTime(), nil
}

type nfsStreamFile struct {
	file   *nfs.File
	target *nfs.Target
	mount  *nfs.Mount
}

func (f *nfsStreamFile) Read(p []byte) (int, error)                { return f.file.Read(p) }
func (f *nfsStreamFile) Seek(off int64, whence int) (int64, error) { return f.file.Seek(off, whence) }
func (f *nfsStreamFile) Close() error {
	_ = f.file.Close()
	f.target.Close()
	_ = f.mount.Unmount()
	f.mount.Close()
	return nil
}

func (n *NFSFS) WriteFile(_ context.Context, p string, data []byte) error {
	inner := n.nfsInnerPath(p)
	if inner == "." {
		return errors.New("无法向 NFS 根目录写入文件")
	}
	return n.withRetry(func(v *nfs.Target) error {
		f, err := v.OpenFile(inner, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.Write(data)
		return err
	})
}

func (n *NFSFS) Remove(_ context.Context, p string) error {
	inner := n.nfsInnerPath(p)
	if inner == "." {
		return nil
	}
	return n.withRetry(func(v *nfs.Target) error {
		err := v.Remove(inner)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	})
}

func (n *NFSFS) withRetry(fn func(v *nfs.Target) error) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	v, err := n.ensureTargetLocked()
	if err != nil {
		return err
	}
	if err := fn(v); err == nil || os.IsNotExist(err) {
		return err
	}
	n.resetLocked()
	v, err = n.ensureTargetLocked()
	if err != nil {
		return err
	}
	return fn(v)
}

func (n *NFSFS) Join(elem ...string) string {
	if len(elem) == 0 {
		return n.formatPath("/")
	}
	firstRel := n.extractRelPath(elem[0])
	parts := append([]string{firstRel}, elem[1:]...)
	return n.formatPath(CleanRemoteRelPath(path.Join(parts...)))
}

func (n *NFSFS) Dir(p string) string {
	return n.formatPath(CleanRemoteRelPath(path.Dir(n.extractRelPath(p))))
}

func (n *NFSFS) Base(p string) string {
	rel := n.extractRelPath(p)
	if rel == "/" {
		return "/"
	}
	return path.Base(rel)
}

func (n *NFSFS) Clean(p string) string {
	return n.formatPath(n.extractRelPath(p))
}
