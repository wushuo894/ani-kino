package webdavsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const (
	ProviderWebDAV = "webdav"
	ProviderICloud = "icloud"
)

// Backend 抽象云同步底层存储读写接口（WebDAV 与 iCloud Drive 共用上层 ZIP 归档与自动同步引擎）。
type Backend interface {
	EnsureDir(ctx context.Context, subDir string) error
	Put(ctx context.Context, relPath string, data []byte, contentType string) error
	PutIfUnchanged(ctx context.Context, path string, data, previous []byte, revision string) error
	Get(ctx context.Context, relPath string) ([]byte, error)
	GetIfChanged(ctx context.Context, relPath, revision string) ([]byte, string, error)
	Delete(ctx context.Context, relPath string) error
	ListDir(ctx context.Context, subDir string) ([]RemoteEntry, error)
	TestReadWrite(ctx context.Context) error
}

// NormalizeProvider 规范化同步提供方标识，未知值回退到 webdav。
func NormalizeProvider(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), ProviderICloud) {
		return ProviderICloud
	}
	return ProviderWebDAV
}

// IsConfigured 判断当前同步配置是否已具备执行条件。
func IsConfigured(cfg model.WebDAVSyncConfig) bool {
	if NormalizeProvider(cfg.Provider) == ProviderICloud {
		return DetectICloudDrive(cfg.ICloudSubDir).Available
	}
	return strings.TrimSpace(cfg.URL) != ""
}

// NewBackend 根据同步配置创建对应的存储后端（WebDAV 或 iCloud Drive）。
func NewBackend(cfg model.WebDAVSyncConfig) (Backend, error) {
	if NormalizeProvider(cfg.Provider) == ProviderICloud {
		return NewICloudClient(cfg.ICloudSubDir)
	}
	return NewClient(cfg)
}

// sanitizeICloudSubDir 清理 iCloud Drive 子目录名，禁止路径穿越。
func sanitizeICloudSubDir(raw string) string {
	cleaned := strings.Trim(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
	if cleaned == "" || cleaned == "." || strings.Contains(cleaned, "..") {
		return "AniKino"
	}
	return cleaned
}

// DetectICloudDrive 检测当前设备是否已开启 iCloud Drive 并返回同步目录路径。
func DetectICloudDrive(subDir string) model.ICloudDriveStatus {
	sub := sanitizeICloudSubDir(subDir)
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return model.ICloudDriveStatus{
			Available: false,
			Reason:    "无法获取当前用户主目录",
		}
	}

	switch runtime.GOOS {
	case "darwin":
		root := filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs")
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			return model.ICloudDriveStatus{
				Available: true,
				RootDir:   root,
				SyncDir:   filepath.Join(root, filepath.FromSlash(sub)),
			}
		}
		return model.ICloudDriveStatus{
			Available: false,
			RootDir:   root,
			SyncDir:   filepath.Join(root, filepath.FromSlash(sub)),
			Reason:    "未检测到 macOS iCloud Drive，请在「系统设置 → Apple 账户 → iCloud」中开启 iCloud 云盘",
		}
	case "windows":
		candidates := []string{
			filepath.Join(home, "iCloudDrive"),
		}
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			candidates = append(candidates,
				filepath.Join(localAppData, "Packages", "AppleInc.iCloud_nzyj5cx40ttqa", "LocalCache", "Local", "iCloudDrive"),
			)
		}
		for _, root := range candidates {
			if st, err := os.Stat(root); err == nil && st.IsDir() {
				return model.ICloudDriveStatus{
					Available: true,
					RootDir:   root,
					SyncDir:   filepath.Join(root, filepath.FromSlash(sub)),
				}
			}
		}
		return model.ICloudDriveStatus{
			Available: false,
			RootDir:   candidates[0],
			SyncDir:   filepath.Join(candidates[0], filepath.FromSlash(sub)),
			Reason:    "未检测到 Windows iCloud Drive，请安装 Microsoft Store 版「iCloud」并开启 iCloud 云盘",
		}
	default:
		return model.ICloudDriveStatus{
			Available: false,
			Reason:    "当前操作系统不支持 iCloud Drive，请改用 WebDAV 同步",
		}
	}
}

// ICloudClient 基于 iCloud Drive 本地映射目录的免签名同步后端。
type ICloudClient struct {
	syncDir string
}

// NewICloudClient 创建指向本机 iCloud Drive 同步子目录的后端。
func NewICloudClient(subDir string) (*ICloudClient, error) {
	status := DetectICloudDrive(subDir)
	if !status.Available {
		if status.Reason != "" {
			return nil, errors.New(status.Reason)
		}
		return nil, errors.New("未检测到可用的 iCloud Drive 目录")
	}
	return &ICloudClient{syncDir: status.SyncDir}, nil
}

func (c *ICloudClient) resolvePath(relPath string) (string, error) {
	rel := strings.Trim(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"), "/")
	if rel == "" {
		return c.syncDir, nil
	}
	if strings.Contains(rel, "..") {
		return "", errors.New("非法的同步相对路径")
	}
	full := filepath.Join(c.syncDir, filepath.FromSlash(rel))
	cleanRoot := filepath.Clean(c.syncDir)
	cleanFull := filepath.Clean(full)
	if cleanFull != cleanRoot && !strings.HasPrefix(cleanFull, cleanRoot+string(filepath.Separator)) {
		return "", errors.New("同步路径越界")
	}
	return cleanFull, nil
}

// EnsureDir 确保 iCloud Drive 下的同步目录或子目录存在。
func (c *ICloudClient) EnsureDir(_ context.Context, subDir string) error {
	target, err := c.resolvePath(subDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return fmt.Errorf("创建 iCloud 同步目录失败：%w", err)
	}
	return nil
}

// Put 采用临时文件 + 原子重命名写入，避免 iCloud 后台进程上传半截文件。
func (c *ICloudClient) Put(_ context.Context, relPath string, data []byte, _ string) error {
	target, err := c.resolvePath(relPath)
	if err != nil {
		return err
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建 iCloud 目录失败：%w", err)
	}
	tmpPath := filepath.Join(dir, fmt.Sprintf(".anikino-tmp-%d", time.Now().UnixNano()))
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("写入 iCloud 临时文件失败：%w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("写入 iCloud 数据失败：%w", err)
	}
	_ = f.Sync()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("关闭 iCloud 临时文件失败：%w", err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("替换 iCloud 同步文件失败：%w", err)
	}
	return nil
}

// 同一进程内串行执行 iCloud 主文件的比较和原子替换。
var iCloudWriteMu sync.Mutex

// PutIfUnchanged 写入前检查本机已可见的云端变更，避免覆盖刚下载的新文件。
func (c *ICloudClient) PutIfUnchanged(ctx context.Context, path string, data, previous []byte, _ string) error {
	iCloudWriteMu.Lock()
	defer iCloudWriteMu.Unlock()
	current, err := c.Get(ctx, path)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if (previous == nil) != errors.Is(err, ErrNotFound) || !bytes.Equal(previous, current) {
		return ErrConflict
	}
	return c.Put(ctx, path, data, "application/zip")
}

// GetIfChanged 按内容识别文件，避免同大小、同修改时间的不同云端版本被跳过。
func (c *ICloudClient) GetIfChanged(ctx context.Context, relPath, previous string) ([]byte, string, error) {
	data, err := c.Get(ctx, relPath)
	if err != nil {
		return nil, "", err
	}
	revision := fmt.Sprintf("%x", sha256.Sum256(data))
	if revision == previous {
		return nil, revision, ErrNotModified
	}
	return data, revision, nil
}

// Get 读取 iCloud Drive 同步文件；若遇到 macOS 优化存储产生的 .icloud 占位符，自动触发下载并等待就绪。
func (c *ICloudClient) Get(ctx context.Context, relPath string) ([]byte, error) {
	target, err := c.resolvePath(relPath)
	if err != nil {
		return nil, err
	}
	if data, err := os.ReadFile(target); err == nil {
		return data, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取 iCloud 同步文件失败：%w", err)
	}

	// 检查是否存在 macOS iCloud 占位文件（.<name>.icloud）
	placeholder := filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+".icloud")
	if _, err := os.Stat(placeholder); err != nil {
		// 只有明确不存在时才允许创建新包，其他访问错误必须阻止覆盖。
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("检查 iCloud 占位文件失败：%w", err)
	}
	if runtime.GOOS == "darwin" {
		_ = exec.CommandContext(ctx, "brctl", "download", target).Run()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if data, rerr := os.ReadFile(target); rerr == nil {
				return data, nil
			}
			time.Sleep(250 * time.Millisecond)
		}
		return nil, errors.New("iCloud 同步文件正在云端下载，请稍后重试")
	}
	return nil, errors.New("iCloud 同步文件尚未下载")
}

// Delete 删除 iCloud Drive 中的同步文件（不存在视为成功）。
func (c *ICloudClient) Delete(_ context.Context, relPath string) error {
	target, err := c.resolvePath(relPath)
	if err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除 iCloud 文件失败：%w", err)
	}
	return nil
}

// ListDir 列出 iCloud Drive 子目录中的文件（按修改时间倒序，自动还原 .icloud 占位符名称）。
func (c *ICloudClient) ListDir(_ context.Context, subDir string) ([]RemoteEntry, error) {
	target, err := c.resolvePath(subDir)
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("列举 iCloud 目录失败：%w", err)
	}

	seen := make(map[string]struct{}, len(items))
	out := make([]RemoteEntry, 0, len(items))
	for _, it := range items {
		name := it.Name()
		if strings.HasPrefix(name, ".anikino-tmp-") || strings.HasPrefix(name, ".anikino-probe-") {
			continue
		}
		// 兼容 .anikino-sync-xxx.zip.icloud 占位文件
		if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".icloud") {
			name = strings.TrimSuffix(strings.TrimPrefix(name, "."), ".icloud")
		} else if strings.HasPrefix(name, ".") {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		var size int64
		var modMs int64
		if info, ierr := it.Info(); ierr == nil {
			size = info.Size()
			modMs = info.ModTime().UnixMilli()
		}
		out = append(out, RemoteEntry{
			Name:       name,
			IsDir:      it.IsDir(),
			Size:       size,
			ModifiedAt: modMs,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ModifiedAt != out[j].ModifiedAt {
			return out[i].ModifiedAt > out[j].ModifiedAt
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}

// TestReadWrite 验证 iCloud Drive 同步目录真实读写权限（macOS 首次访问时会自动唤起系统授权）。
func (c *ICloudClient) TestReadWrite(ctx context.Context) error {
	if err := c.EnsureDir(ctx, ""); err != nil {
		return err
	}
	probe := fmt.Sprintf(".anikino-probe-%d", time.Now().UnixNano())
	if err := c.Put(ctx, probe, []byte("ok"), "text/plain"); err != nil {
		return err
	}
	_ = c.Delete(ctx, probe)
	return nil
}
