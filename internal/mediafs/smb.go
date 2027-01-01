package mediafs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hirochachacha/go-smb2"

	"github.com/wushuo894/ani-kino/internal/model"
)

// SMBFS 基于纯 Go go-smb2 实现的 SMB2/SMB3 远程文件系统，支持共享枚举、断线重连与 Range 流式读取。
type SMBFS struct {
	sourceID    string
	addr        string
	username    string
	password    string
	domain      string
	reqInterval time.Duration

	mu       sync.Mutex
	conn     net.Conn
	session  *smb2.Session
	shares   map[string]*smb2.Share
	lastReq  time.Time
}

// NewSMB 根据播放源配置构造 SMB2/3 文件系统实例（支持 smb://host:445 或 host[:port]）。
func NewSMB(src model.MediaSource) (*SMBFS, error) {
	addr, err := parseSMBAddress(src.URL)
	if err != nil {
		return nil, err
	}
	user := strings.TrimSpace(src.Username)
	domain := ""
	if idx := strings.IndexAny(user, `\/`); idx > 0 {
		domain = user[:idx]
		user = user[idx+1:]
	}
	var interval time.Duration
	if src.ScrapeDelayMs > 0 {
		d := src.ScrapeDelayMs
		if d > 30000 {
			d = 30000
		}
		interval = time.Duration(d) * time.Millisecond
	}
	return &SMBFS{
		sourceID:    src.ID,
		addr:        addr,
		username:    user,
		password:    src.Password,
		domain:      domain,
		reqInterval: interval,
		shares:      make(map[string]*smb2.Share),
	}, nil
}

func parseSMBAddress(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("SMB 服务器地址不能为空")
	}
	if !strings.Contains(s, "://") {
		s = "smb://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("无效的 SMB 地址：%s", raw)
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "445"
	}
	return net.JoinHostPort(host, port), nil
}

func (s *SMBFS) Scheme() string { return model.SourceSMB }

func (s *SMBFS) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetLocked()
	return nil
}

func (s *SMBFS) resetLocked() {
	for k, sh := range s.shares {
		if sh != nil {
			_ = sh.Umount()
		}
		delete(s.shares, k)
	}
	if s.session != nil {
		_ = s.session.Logoff()
		s.session = nil
	}
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
}

func (s *SMBFS) dialSessionLocked(ctx context.Context) (*smb2.Session, error) {
	if s.session != nil {
		return s.session, nil
	}
	dialer := &net.Dialer{Timeout: 12 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", s.addr)
	if err != nil {
		return nil, fmt.Errorf("连接 SMB 服务器失败（%s）：%w", s.addr, err)
	}
	d := &smb2.Dialer{
		Initiator: &smb2.NTLMInitiator{
			User:     s.username,
			Password: s.password,
			Domain:   s.domain,
		},
	}
	sess, err := d.DialContext(ctx, conn)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("SMB 认证失败：%w", err)
	}
	s.conn = conn
	s.session = sess
	return sess, nil
}

func (s *SMBFS) mountShareLocked(ctx context.Context, shareName string) (*smb2.Share, error) {
	if sh, ok := s.shares[shareName]; ok && sh != nil {
		return sh, nil
	}
	sess, err := s.dialSessionLocked(ctx)
	if err != nil {
		return nil, err
	}
	sh, err := sess.WithContext(ctx).Mount(shareName)
	if err != nil {
		return nil, fmt.Errorf("挂载 SMB 共享「%s」失败：%w", shareName, err)
	}
	s.shares[shareName] = sh
	return sh, nil
}

func (s *SMBFS) throttle(ctx context.Context) error {
	if s.reqInterval <= 0 {
		return ctx.Err()
	}
	s.mu.Lock()
	now := time.Now()
	var wait time.Duration
	if !s.lastReq.IsZero() {
		next := s.lastReq.Add(s.reqInterval)
		if next.After(now) {
			wait = next.Sub(now)
			s.lastReq = next
		} else {
			s.lastReq = now
		}
	} else {
		s.lastReq = now
	}
	s.mu.Unlock()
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

func (s *SMBFS) extractRelPath(p string) string {
	if _, _, rel, ok := ParseRemotePath(p); ok {
		return rel
	}
	return CleanRemoteRelPath(p)
}

func (s *SMBFS) formatPath(rel string) string {
	if s.sourceID == "" {
		return CleanRemoteRelPath(rel)
	}
	return FormatRemotePath(model.SourceSMB, s.sourceID, rel)
}

// splitSharePath 将相对路径（如 /Media/Anime/01.mkv）拆分为共享名（Media）与共享内路径（Anime/01.mkv）。
func (s *SMBFS) splitSharePath(p string) (shareName, inner string) {
	rel := strings.TrimPrefix(s.extractRelPath(p), "/")
	if rel == "" {
		return "", ""
	}
	idx := strings.IndexByte(rel, '/')
	if idx < 0 {
		return rel, "."
	}
	inner = strings.Trim(rel[idx+1:], "/")
	if inner == "" {
		inner = "."
	}
	return rel[:idx], inner
}

// TestConnection 校验 SMB 连通性、凭据与共享访问权限。
func (s *SMBFS) TestConnection(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.dialSessionLocked(ctx)
	if err != nil {
		return err
	}
	_, err = sess.WithContext(ctx).ListSharenames()
	return err
}

func (s *SMBFS) Stat(ctx context.Context, p string) (Entry, error) {
	shareName, inner := s.splitSharePath(p)
	if shareName == "" {
		return Entry{Name: "/", Path: s.formatPath("/"), IsDir: true}, nil
	}
	if inner == "." {
		return Entry{Name: shareName, Path: s.formatPath("/" + shareName), IsDir: true}, nil
	}
	var info os.FileInfo
	err := s.withRetry(ctx, func() error {
		sh, mErr := s.mountShareLocked(ctx, shareName)
		if mErr != nil {
			return mErr
		}
		var statErr error
		info, statErr = sh.WithContext(ctx).Stat(inner)
		return statErr
	})
	if err != nil {
		if os.IsNotExist(err) {
			return Entry{}, osErrNotExist(p)
		}
		return Entry{}, err
	}
	rel := "/" + shareName + "/" + inner
	return Entry{
		Name:    info.Name(),
		Path:    s.formatPath(rel),
		IsDir:   info.IsDir(),
		Size:    info.Size(),
		ModTime: info.ModTime(),
	}, nil
}

func (s *SMBFS) ReadDir(ctx context.Context, dir string) ([]Entry, error) {
	if err := s.throttle(ctx); err != nil {
		return nil, err
	}
	shareName, inner := s.splitSharePath(dir)
	if shareName == "" {
		var names []string
		err := s.withRetry(ctx, func() error {
			sess, dErr := s.dialSessionLocked(ctx)
			if dErr != nil {
				return dErr
			}
			var lErr error
			names, lErr = sess.WithContext(ctx).ListSharenames()
			return lErr
		})
		if err != nil {
			return nil, err
		}
		out := make([]Entry, 0, len(names))
		for _, n := range names {
			// 过滤 Windows / NAS 系统隐藏共享（IPC$ / ADMIN$ / print$ 等）
			if n == "" || strings.HasSuffix(n, "$") {
				continue
			}
			out = append(out, Entry{
				Name:  n,
				Path:  s.formatPath("/" + n),
				IsDir: true,
			})
		}
		return out, nil
	}

	var infos []os.FileInfo
	err := s.withRetry(ctx, func() error {
		sh, mErr := s.mountShareLocked(ctx, shareName)
		if mErr != nil {
			return mErr
		}
		var rErr error
		infos, rErr = sh.WithContext(ctx).ReadDir(inner)
		return rErr
	})
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(infos))
	for _, fi := range infos {
		name := fi.Name()
		if name == "." || name == ".." {
			continue
		}
		var rel string
		if inner == "." {
			rel = "/" + shareName + "/" + name
		} else {
			rel = "/" + shareName + "/" + inner + "/" + name
		}
		out = append(out, Entry{
			Name:    name,
			Path:    s.formatPath(rel),
			IsDir:   fi.IsDir(),
			Size:    fi.Size(),
			ModTime: fi.ModTime(),
		})
	}
	return out, nil
}

func (s *SMBFS) ListSubDirs(ctx context.Context, dir string) ([]Entry, error) {
	entries, err := s.ReadDir(ctx, dir)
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
func (s *SMBFS) ReadFile(ctx context.Context, p string) ([]byte, error) {
	return s.ReadFilePrefix(ctx, p, maxReadFileBytes)
}

// ReadFilePrefix 在读取流时限制字节数，不依赖目录清单中的文件大小。
func (s *SMBFS) ReadFilePrefix(ctx context.Context, p string, limit int64) ([]byte, error) {
	limit = min(limit, maxReadFileBytes)
	if err := s.throttle(ctx); err != nil {
		return nil, err
	}
	shareName, inner := s.splitSharePath(p)
	if shareName == "" || inner == "." {
		return nil, osErrNotExist(p)
	}
	var data []byte
	err := s.withRetry(ctx, func() error {
		sh, mErr := s.mountShareLocked(ctx, shareName)
		if mErr != nil {
			return mErr
		}
		f, oErr := sh.WithContext(ctx).Open(inner)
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

// OpenSeekable 复用当前 SMBFS 的共享挂载会话打开可随机 Seek 文件流（断线自动重连一次），
// 避免 mpv 每次 Range/Seek 请求都重新走 TCP Dial → NTLM 认证 → Mount 共享的全流程。
func (s *SMBFS) OpenSeekable(ctx context.Context, p string) (io.ReadSeekCloser, string, time.Time, error) {
	shareName, inner := s.splitSharePath(p)
	if shareName == "" || inner == "." {
		return nil, "", time.Time{}, osErrNotExist(p)
	}

	openOnce := func() (*smb2.File, os.FileInfo, error) {
		s.mu.Lock()
		sh, err := s.mountShareLocked(ctx, shareName)
		s.mu.Unlock()
		if err != nil {
			return nil, nil, err
		}
		f, err := sh.Open(inner)
		if err != nil {
			return nil, nil, err
		}
		info, statErr := f.Stat()
		if statErr != nil || info.IsDir() {
			_ = f.Close()
			if statErr != nil {
				return nil, nil, statErr
			}
			return nil, nil, osErrNotExist(p)
		}
		return f, info, nil
	}

	f, info, err := openOnce()
	if err != nil {
		if os.IsNotExist(err) || errors.Is(err, ErrNotExist) {
			return nil, "", time.Time{}, osErrNotExist(p)
		}
		// 连接可能已被 NAS 空闲断开，重置会话后重试一次
		s.mu.Lock()
		s.resetLocked()
		s.mu.Unlock()
		f, info, err = openOnce()
		if err != nil {
			if os.IsNotExist(err) || errors.Is(err, ErrNotExist) {
				return nil, "", time.Time{}, osErrNotExist(p)
			}
			return nil, "", time.Time{}, err
		}
	}
	return &smbStreamFile{file: f}, info.Name(), info.ModTime(), nil
}

// smbStreamFile 仅持有本次请求打开的文件，共享挂载、会话和连接由 SMBFS 统一释放。
type smbStreamFile struct {
	file *smb2.File
}

func (f *smbStreamFile) Read(p []byte) (int, error)               { return f.file.Read(p) }
func (f *smbStreamFile) Seek(off int64, whence int) (int64, error) { return f.file.Seek(off, whence) }

// Close 结束一次 Range 请求，不影响使用同一会话的其他文件流。
func (f *smbStreamFile) Close() error { return f.file.Close() }

func (s *SMBFS) WriteFile(ctx context.Context, p string, data []byte) error {
	shareName, inner := s.splitSharePath(p)
	if shareName == "" || inner == "." {
		return errors.New("无法向 SMB 根目录写入文件")
	}
	return s.withRetry(ctx, func() error {
		sh, mErr := s.mountShareLocked(ctx, shareName)
		if mErr != nil {
			return mErr
		}
		return sh.WithContext(ctx).WriteFile(inner, data, 0o644)
	})
}

func (s *SMBFS) Remove(ctx context.Context, p string) error {
	shareName, inner := s.splitSharePath(p)
	if shareName == "" || inner == "." {
		return nil
	}
	return s.withRetry(ctx, func() error {
		sh, mErr := s.mountShareLocked(ctx, shareName)
		if mErr != nil {
			return mErr
		}
		err := sh.WithContext(ctx).Remove(inner)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	})
}

func (s *SMBFS) withRetry(ctx context.Context, fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := fn()
	if err == nil || os.IsNotExist(err) || ctx.Err() != nil {
		return err
	}
	// NAS 空闲断线时重置会话并自动重连重试一次
	s.resetLocked()
	return fn()
}

func (s *SMBFS) Join(elem ...string) string {
	if len(elem) == 0 {
		return s.formatPath("/")
	}
	firstRel := s.extractRelPath(elem[0])
	parts := append([]string{firstRel}, elem[1:]...)
	return s.formatPath(CleanRemoteRelPath(path.Join(parts...)))
}

func (s *SMBFS) Dir(p string) string {
	return s.formatPath(CleanRemoteRelPath(path.Dir(s.extractRelPath(p))))
}

func (s *SMBFS) Base(p string) string {
	rel := s.extractRelPath(p)
	if rel == "/" {
		return "/"
	}
	return path.Base(rel)
}

func (s *SMBFS) Clean(p string) string {
	return s.formatPath(s.extractRelPath(p))
}
