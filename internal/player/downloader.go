package player

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

const (
	mpvDarwinBuildAPI     = "https://api.github.com/repos/media-kit/libmpv-darwin-build/releases/latest"
	mpvDarwinReleasePage  = "https://github.com/media-kit/libmpv-darwin-build/releases/latest"
	mpvDarwinRepoPath     = "media-kit/libmpv-darwin-build"
	mpvGitReleaseAPI      = "https://api.github.com/repos/mpv-player/mpv/releases/tags/git-release"
	mpvGitReleasePage     = "https://github.com/mpv-player/mpv/releases/tag/git-release"
	mpvGitRepoPath        = "mpv-player/mpv"
	anime4kReleaseURL     = "https://github.com/bloc97/Anime4K/releases/download/v4.0.1/Anime4K_v4.0.zip"
	anime4kReleasePage    = "https://github.com/bloc97/Anime4K/releases/tag/v4.0.1"
	notoFontURL           = "https://github.com/notofonts/noto-cjk/raw/main/Sans/OTF/SimplifiedChinese/NotoSansCJKsc-Medium.otf"
	notoFontFileName      = "NotoSansCJKsc-Medium.otf"
	ffmpegWin64URL        = "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-win64-gpl.zip"
	ffmpegWinARM64URL     = "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-winarm64-gpl.zip"
	mpvAssetCacheTTL      = 15 * time.Minute
)

type mpvAssetInfo struct {
	Name            string
	URL             string
	Size            int64
	SHA256          string // 仅在 GitHub API 实时返回 digest 时填充，绝不硬编码
	FromWebFallback bool
}

type mpvAssetCacheEntry struct {
	info     mpvAssetInfo
	cachedAt time.Time
}

var (
	mpvAssetCacheMu sync.Mutex
	mpvAssetCache   = map[string]mpvAssetCacheEntry{}
	ghDownloadRe    = regexp.MustCompile(`href="(/[^"']+/releases/download/[^"']+)"`)
)

// DownloadMPVRuntime 自动下载对应平台的同进程 libmpv 动态库并解压到 runtimeDir/libmpv。
func DownloadMPVRuntime(ctx context.Context, runtimeDir string, onProgress func(stage string, pct int)) error {
	if runtime.GOOS == "linux" {
		return installLinuxLibmpv(ctx, onProgress)
	}
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return err
	}
	libDir := filepath.Join(runtimeDir, "libmpv")
	if onProgress != nil {
		onProgress("正在获取 libmpv 动态库发布信息...", 3)
	}

	client := netproxy.SharedHTTPClient(false, 5*time.Minute)
	asset, err := resolveMPVAsset(ctx, client, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	if asset.FromWebFallback {
		log.Printf("[AniKino][Player] GitHub API 受限，已切换网页源下载 %s（跳过 SHA-256 校验，使用本地完整性与加载自检）", asset.Name)
	}

	if onProgress != nil {
		onProgress("正在下载 "+asset.Name+"...", 8)
	}
	tmpFile := filepath.Join(runtimeDir, fmt.Sprintf(".libmpv-pkg-%d.tmp", time.Now().UnixNano()))
	defer os.Remove(tmpFile)

	if err := downloadFileVerified(ctx, client, asset.URL, tmpFile, asset.Size, asset.SHA256, "正在下载 libmpv", 8, 48, onProgress); err != nil {
		return fmt.Errorf("下载 libmpv 动态库失败：%w", err)
	}

	if onProgress != nil {
		onProgress("正在解压并校验 libmpv 动态库...", 58)
	}
	stageDir, err := os.MkdirTemp(runtimeDir, ".libmpv-stage-")
	if err != nil {
		return fmt.Errorf("创建 libmpv 临时目录失败：%w", err)
	}
	stageMoved := false
	defer func() {
		if !stageMoved {
			_ = os.RemoveAll(stageDir)
		}
	}()

	if strings.HasSuffix(strings.ToLower(asset.Name), ".tar.gz") {
		if err := extractTarGzFlatDylibs(tmpFile, stageDir); err != nil {
			return err
		}
	} else {
		if err := extractRuntimeZip(tmpFile, stageDir); err != nil {
			return err
		}
	}

	// macOS 为所有 .dylib 补齐 @loader_path rpath 并 ad-hoc 重签名、清除隔离属性
	if runtime.GOOS == "darwin" {
		finalizeDarwinDylibs(stageDir)
	}
	if findLibmpvInDir(stageDir) == "" {
		return errors.New("解压完成的 libmpv 压缩包中未找到主动态库文件，请重试或手动导入")
	}

	rollback, cleanupBackup, err := swapDirectoryAtomic(stageDir, libDir)
	if err != nil {
		return fmt.Errorf("安装 libmpv 目录失败：%w", err)
	}
	stageMoved = true

	// 在最终目录中真实 dlopen + 探测 mpv_client_api_version 符号，确保动态库与依赖链可用；失败则回滚旧库。
	if onProgress != nil {
		onProgress("正在验证 libmpv 动态库可加载性...", 62)
	}
	mainLib := findLibmpvInDir(libDir)
	if mainLib == "" {
		rollback()
		return errors.New("安装后未在目标目录找到 libmpv 主动态库")
	}
	if err := verifySharedLibSymbol(mainLib, "mpv_client_api_version"); err != nil {
		rollback()
		return fmt.Errorf("libmpv 动态库加载自检失败，已回滚：%w", err)
	}
	cleanupBackup()

	if onProgress != nil {
		onProgress("libmpv 内核已就绪", 65)
	}
	return nil
}

// findLibmpvInDir 在指定目录中定位当前平台的 libmpv 主动态库。
func findLibmpvInDir(libDir string) string {
	var names []string
	switch runtime.GOOS {
	case "darwin":
		names = []string{"libmpv.2.dylib", "libmpv.dylib"}
	case "windows":
		names = []string{"libmpv-2.dll", "mpv-2.dll", "mpv-1.dll", "libmpv.dll"}
	default:
		names = []string{"libmpv.so.2", "libmpv.so.1", "libmpv.so"}
	}
	for _, n := range names {
		p := filepath.Join(libDir, n)
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			return p
		}
	}
	return ""
}

// swapDirectoryAtomic 将已准备好的临时 staging 目录原子切换至 targetDir，返回回滚与清理备份回调。
func swapDirectoryAtomic(stageDir, targetDir string) (rollback func(), cleanupBackup func(), err error) {
	backupDir := ""
	if _, statErr := os.Stat(targetDir); statErr == nil {
		backupDir = fmt.Sprintf("%s.bak.%d", targetDir, time.Now().UnixNano())
		if err := os.Rename(targetDir, backupDir); err != nil {
			return nil, nil, err
		}
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, targetDir)
		}
		return nil, nil, err
	}
	rollback = func() {
		_ = os.RemoveAll(targetDir)
		if backupDir != "" {
			_ = os.Rename(backupDir, targetDir)
		}
	}
	cleanupBackup = func() {
		if backupDir != "" {
			_ = os.RemoveAll(backupDir)
		}
	}
	return rollback, cleanupBackup, nil
}

// parseGitHubSHA256Digest 解析 GitHub Release API 资产的 digest 字段（形如 "sha256:<64hex>"）。
func parseGitHubSHA256Digest(digest string) string {
	s := strings.TrimSpace(strings.ToLower(digest))
	hexStr, ok := strings.CutPrefix(s, "sha256:")
	if !ok || len(hexStr) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(hexStr); err != nil {
		return ""
	}
	return hexStr
}

func matchMPVAssetName(goos, goarch, assetName string) bool {
	switch goos {
	case "darwin":
		archTag := "amd64"
		if goarch == "arm64" {
			archTag = "arm64"
		}
		wantSuffix := fmt.Sprintf("_macos-%s-video-full.tar.gz", archTag)
		return strings.HasPrefix(assetName, "libmpv-libs_") && strings.HasSuffix(assetName, wantSuffix)
	case "windows":
		suffix := "-x86_64-w64-mingw32-gpl.zip"
		if goarch == "arm64" {
			suffix = "-aarch64-w64-mingw32-gpl.zip"
		}
		lower := strings.ToLower(assetName)
		return strings.HasPrefix(lower, "libmpv-") && strings.HasSuffix(lower, suffix)
	default:
		return false
	}
}

func resolveMPVAsset(ctx context.Context, client *http.Client, goos, goarch string) (mpvAssetInfo, error) {
	if goos != "darwin" && goos != "windows" {
		return mpvAssetInfo{}, errors.New("当前平台暂不支持自动下载预编译 libmpv，请在设置中手动指定路径")
	}
	cacheKey := goos + "/" + goarch
	mpvAssetCacheMu.Lock()
	if entry, ok := mpvAssetCache[cacheKey]; ok && time.Since(entry.cachedAt) < mpvAssetCacheTTL {
		mpvAssetCacheMu.Unlock()
		return entry.info, nil
	}
	mpvAssetCacheMu.Unlock()

	apiURL := mpvGitReleaseAPI
	if goos == "darwin" {
		apiURL = mpvDarwinBuildAPI
	}
	info, rateLimited, err := resolveMPVAssetFromAPI(ctx, client, apiURL, goos, goarch)
	if err != nil && rateLimited {
		// GitHub REST API 触发 403/429 流控时，自动降级到网页端解析下载链接并跳过 SHA-256。
		var webErr error
		info, webErr = resolveMPVAssetFromWeb(ctx, client, "https://github.com", goos, goarch)
		if webErr != nil {
			return mpvAssetInfo{}, fmt.Errorf("GitHub API 触发流控且备用地址解析失败，请稍后重试、开启代理或使用手动导入（%v）", webErr)
		}
		err = nil
	}
	if err != nil {
		return mpvAssetInfo{}, err
	}

	mpvAssetCacheMu.Lock()
	mpvAssetCache[cacheKey] = mpvAssetCacheEntry{info: info, cachedAt: time.Now()}
	mpvAssetCacheMu.Unlock()
	return info, nil
}

func resolveMPVAssetFromAPI(ctx context.Context, client *http.Client, apiURL, goos, goarch string) (mpvAssetInfo, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return mpvAssetInfo{}, false, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return mpvAssetInfo{}, false, fmt.Errorf("查询 libmpv 发布信息失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return mpvAssetInfo{}, true, fmt.Errorf("GitHub API 请求受限（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return mpvAssetInfo{}, false, fmt.Errorf("查询 libmpv 发布信息返回异常状态码：%d", resp.StatusCode)
	}

	var release struct {
		Assets []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Size               int64  `json:"size"`
			Digest             string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return mpvAssetInfo{}, false, fmt.Errorf("解析发布资产列表失败：%w", err)
	}
	for _, asset := range release.Assets {
		if matchMPVAssetName(goos, goarch, asset.Name) {
			return mpvAssetInfo{
				Name:   asset.Name,
				URL:    asset.BrowserDownloadURL,
				Size:   asset.Size,
				SHA256: parseGitHubSHA256Digest(asset.Digest),
			}, false, nil
		}
	}
	return mpvAssetInfo{}, false, fmt.Errorf("未找到适配 %s/%s 的 libmpv 动态库包", goos, goarch)
}

// resolveMPVAssetFromWeb 在 GitHub API 触发流控时，通过标准 302 重定向与 /releases/download/ URL 模式解析下载链接，不依赖 HTML DOM 结构。
func resolveMPVAssetFromWeb(ctx context.Context, client *http.Client, ghBase, goos, goarch string) (mpvAssetInfo, error) {
	base := strings.TrimRight(ghBase, "/")
	var repo, tag string
	switch goos {
	case "darwin":
		repo = mpvDarwinRepoPath
		latestURL := base + "/" + repo + "/releases/latest"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
		if err != nil {
			return mpvAssetInfo{}, err
		}
		req.Header.Set("User-Agent", model.UserAgent())
		resp, err := client.Do(req)
		if err != nil {
			return mpvAssetInfo{}, err
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return mpvAssetInfo{}, fmt.Errorf("获取最新版本标签失败（HTTP %d）", resp.StatusCode)
		}
		finalPath := resp.Request.URL.Path
		idx := strings.Index(finalPath, "/releases/tag/")
		if idx < 0 {
			return mpvAssetInfo{}, errors.New("无法从重定向地址解析最新版本号")
		}
		tag = strings.Trim(finalPath[idx+len("/releases/tag/"):], "/")
		if tag == "" {
			return mpvAssetInfo{}, errors.New("最新版本号为空")
		}
	case "windows":
		repo = mpvGitRepoPath
		tag = "git-release"
	default:
		return mpvAssetInfo{}, fmt.Errorf("不支持的平台：%s/%s", goos, goarch)
	}

	assetsURL := fmt.Sprintf("%s/%s/releases/expanded_assets/%s", base, repo, url.PathEscape(tag))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetsURL, nil)
	if err != nil {
		return mpvAssetInfo{}, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := client.Do(req)
	if err != nil {
		return mpvAssetInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return mpvAssetInfo{}, fmt.Errorf("获取版本资产列表失败（HTTP %d）", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return mpvAssetInfo{}, err
	}
	matches := ghDownloadRe.FindAllStringSubmatch(string(body), -1)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		relPath := m[1]
		name := filepath.Base(relPath)
		if decoded, decErr := url.PathUnescape(name); decErr == nil && decoded != "" {
			name = decoded
		}
		if matchMPVAssetName(goos, goarch, name) {
			return mpvAssetInfo{
				Name:            name,
				URL:             base + relPath,
				FromWebFallback: true,
			}, nil
		}
	}
	return mpvAssetInfo{}, fmt.Errorf("未在网页发布页找到适配 %s/%s 的 libmpv 动态库包", goos, goarch)
}

// downloadFileVerified 流式下载文件至 dstPath，严格校验 Content-Length/expectedSize 截断，并在存在 expectedSHA256 时校验哈希。
func downloadFileVerified(
	ctx context.Context,
	client *http.Client,
	downloadURL, dstPath string,
	expectedSize int64,
	expectedSHA256 string,
	progressLabel string,
	pctStart, pctSpan int,
	onProgress func(stage string, pct int),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("下载触发源站流控（HTTP %d），请稍后重试、开启代理或使用手动导入", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("返回异常状态码：%d", resp.StatusCode)
	}

	out, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	total := resp.ContentLength
	if total <= 0 && expectedSize > 0 {
		total = expectedSize
	}
	var downloaded int64
	hasher := sha256.New()
	tracker := newDownloadSpeedTracker()
	buf := make([]byte, 64*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if _, writeErr := out.Write(chunk); writeErr != nil {
				_ = out.Close()
				_ = os.Remove(dstPath)
				return writeErr
			}
			_, _ = hasher.Write(chunk)
			downloaded += int64(n)
			if onProgress != nil {
				spdStr, shouldEmit := tracker.sample(downloaded)
				if shouldEmit {
					pct := pctStart + pctSpan/2
					if total > 0 {
						pct = pctStart + int(downloaded*int64(pctSpan)/total)
						if pct > pctStart+pctSpan {
							pct = pctStart + pctSpan
						}
					}
					onProgress(formatDownloadProgress(progressLabel, downloaded, total, spdStr), pct)
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = out.Close()
			_ = os.Remove(dstPath)
			return readErr
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dstPath)
		return err
	}
	if downloaded <= 0 {
		_ = os.Remove(dstPath)
		return errors.New("下载内容为空")
	}
	if resp.ContentLength > 0 && downloaded != resp.ContentLength {
		_ = os.Remove(dstPath)
		return fmt.Errorf("文件下载不完整（已下载 %d / 期望 %d 字节）", downloaded, resp.ContentLength)
	}
	if expectedSize > 0 && downloaded != expectedSize {
		_ = os.Remove(dstPath)
		return fmt.Errorf("文件大小与发布信息不符（已下载 %d / 期望 %d 字节）", downloaded, expectedSize)
	}
	if expectedSHA256 != "" {
		actual := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(actual, expectedSHA256) {
			_ = os.Remove(dstPath)
			return fmt.Errorf("文件 SHA-256 校验未通过（期望 %s，实际 %s）", expectedSHA256[:12], actual[:12])
		}
	}
	return nil
}

func extractTarGzFlatDylibs(tarGzPath, targetDir string) error {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return fmt.Errorf("打开 libmpv 压缩包失败：%w", err)
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("解析 gzip 失败：%w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	extracted := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("读取 tar 内容失败：%w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		base := filepath.Base(hdr.Name)
		if !strings.HasSuffix(base, ".dylib") {
			continue
		}
		dest := filepath.Join(targetDir, base)
		_ = os.Remove(dest)
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, tr)
		_ = out.Close()
		if copyErr != nil {
			return copyErr
		}
		extracted++
	}
	if extracted == 0 {
		return errors.New("压缩包中未找到任何 .dylib 动态库文件")
	}
	return nil
}

func extractRuntimeZip(zipPath, targetDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("打开内核压缩包失败：%w", err)
	}
	defer zr.Close()

	cleanTarget := filepath.Clean(targetDir)
	for _, f := range zr.File {
		dest := filepath.Join(cleanTarget, f.Name)
		if !strings.HasPrefix(filepath.Clean(dest), cleanTarget+string(filepath.Separator)) && filepath.Clean(dest) != cleanTarget {
			continue
		}

		mode := f.Mode()
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}

		// 还原 macOS Frameworks 中的符号链接（.dylib 版本软链）
		if mode&os.ModeSymlink != 0 {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			linkBytes, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				return err
			}
			_ = os.Remove(dest)
			if err := os.Symlink(string(linkBytes), dest); err != nil {
				return err
			}
			continue
		}

		rc, err := f.Open()
		if err != nil {
			return err
		}
		_ = os.Remove(dest)
		perm := mode.Perm()
		if perm == 0 {
			perm = 0o644
		}
		dst, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(dst, rc)
		_ = dst.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

func extractTarGz(tarGzPath, targetDir string) error {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return fmt.Errorf("打开 tar.gz 内核包失败：%w", err)
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("解析 gzip 失败：%w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	cleanTarget := filepath.Clean(targetDir)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("读取 tar 内容失败：%w", err)
		}
		dest := filepath.Join(cleanTarget, hdr.Name)
		if !strings.HasPrefix(filepath.Clean(dest), cleanTarget+string(filepath.Separator)) && filepath.Clean(dest) != cleanTarget {
			continue
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			_ = os.Remove(dest)
			if err := os.Symlink(hdr.Linkname, dest); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			_ = os.Remove(dest)
			perm := os.FileMode(hdr.Mode).Perm()
			if perm == 0 {
				perm = 0o644
			}
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, tr)
			_ = out.Close()
			if copyErr != nil {
				return copyErr
			}
		}
	}
	return nil
}

// HasFallbackFont 检查字幕兜底字体是否已安装（默认思源黑体，也兼容用户自行导入的 .otf/.ttf/.ttc 字体）。
func HasFallbackFont(fontDir string) bool {
	if info, err := os.Stat(filepath.Join(fontDir, notoFontFileName)); err == nil && !info.IsDir() && info.Size() > 100*1024 {
		return true
	}
	entries, err := os.ReadDir(fontDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || !isFontFileName(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && info.Size() > 100*1024 {
			return true
		}
	}
	return false
}

func isFontFileName(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".otf" || ext == ".ttf" || ext == ".ttc"
}

// DownloadFallbackFont 自动下载开源思源黑体作为 ASS 字幕缺字兜底字体（含实时进度与自动重试）。
func DownloadFallbackFont(ctx context.Context, fontDir string, onProgress func(stage string, pct int)) error {
	if HasFallbackFont(fontDir) {
		return nil
	}
	if err := os.MkdirAll(fontDir, 0o700); err != nil {
		return err
	}

	var lastErr error
	for attempt := 1; attempt <= 2; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt > 1 {
			if onProgress != nil {
				onProgress("兜底字体下载中断，正在自动重试...", 5)
			}
			select {
			case <-time.After(1 * time.Second):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := downloadFallbackFontOnce(ctx, fontDir, onProgress); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	return lastErr
}

// validateFontFile 校验字体文件大小与 OpenType/TrueType 文件头魔数，拦截半路断流或代理返回的 HTML 错误页。
func validateFontFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("无法读取字体文件：%w", err)
	}
	if info.IsDir() || info.Size() < 100*1024 {
		return fmt.Errorf("字体文件不完整（仅 %d 字节）", info.Size())
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return fmt.Errorf("读取字体文件头失败：%w", err)
	}
	valid := bytes.Equal(magic[:], []byte("OTTO")) ||
		bytes.Equal(magic[:], []byte{0x00, 0x01, 0x00, 0x00}) ||
		bytes.Equal(magic[:], []byte("true")) ||
		bytes.Equal(magic[:], []byte("ttcf"))
	if !valid {
		return errors.New("下载内容不是有效的 OpenType/TrueType 字体文件，可能被代理拦截或文件损坏")
	}
	return nil
}

func downloadFallbackFontOnce(ctx context.Context, fontDir string, onProgress func(stage string, pct int)) error {
	if onProgress != nil {
		onProgress("正在下载思源黑体兜底字体...", 5)
	}
	client := netproxy.SharedHTTPClient(false, 5*time.Minute)
	tmpPath := filepath.Join(fontDir, fmt.Sprintf(".%s.%d.tmp", notoFontFileName, time.Now().UnixNano()))
	defer os.Remove(tmpPath)

	if err := downloadFileVerified(ctx, client, notoFontURL, tmpPath, 0, "", "正在下载思源黑体兜底字体", 5, 92, onProgress); err != nil {
		return fmt.Errorf("下载兜底字体失败：%w", err)
	}
	if err := validateFontFile(tmpPath); err != nil {
		return err
	}
	return os.Rename(tmpPath, filepath.Join(fontDir, notoFontFileName))
}

// DownloadShaders 自动下载并解压 Anime4K GLSL 超分着色器包到指定目录（临时目录解压校验后原子切换）。
func DownloadShaders(ctx context.Context, shaderDir string, onProgress func(stage string, pct int)) (int, error) {
	if err := os.MkdirAll(filepath.Dir(shaderDir), 0o700); err != nil {
		return 0, err
	}
	if onProgress != nil {
		onProgress("正在下载 Anime4K 超分着色器包...", 10)
	}
	client := netproxy.SharedHTTPClient(false, 5*time.Minute)
	tmpZip := filepath.Join(filepath.Dir(shaderDir), fmt.Sprintf(".anime4k-%d.zip.tmp", time.Now().UnixNano()))
	defer os.Remove(tmpZip)

	if err := downloadFileVerified(ctx, client, anime4kReleaseURL, tmpZip, 0, "", "正在下载 Anime4K 超分着色器", 10, 70, onProgress); err != nil {
		return 0, fmt.Errorf("下载着色器包失败：%w", err)
	}

	if onProgress != nil {
		onProgress("正在解压并校验 GLSL 着色器文件...", 85)
	}
	stageDir, err := os.MkdirTemp(filepath.Dir(shaderDir), ".shaders-stage-")
	if err != nil {
		return 0, fmt.Errorf("创建着色器临时目录失败：%w", err)
	}
	stageMoved := false
	defer func() {
		if !stageMoved {
			_ = os.RemoveAll(stageDir)
		}
	}()

	count, err := extractGLSLFromZip(tmpZip, stageDir)
	if err != nil {
		return 0, err
	}
	_, cleanupBackup, err := swapDirectoryAtomic(stageDir, shaderDir)
	if err != nil {
		return 0, fmt.Errorf("安装着色器目录失败：%w", err)
	}
	stageMoved = true
	cleanupBackup()

	if onProgress != nil {
		onProgress("着色器安装完成", 100)
	}
	return count, nil
}

func extractGLSLFromZip(zipPath, targetDir string) (int, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0, fmt.Errorf("解压着色器包失败：%w", err)
	}
	defer zr.Close()

	count := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if !strings.EqualFold(filepath.Ext(f.Name), ".glsl") {
			continue
		}
		base := filepath.Base(f.Name)
		rc, err := f.Open()
		if err != nil {
			return 0, fmt.Errorf("读取着色器条目 %s 失败：%w", base, err)
		}
		dstPath := filepath.Join(targetDir, base)
		dst, err := os.Create(dstPath)
		if err != nil {
			_ = rc.Close()
			return 0, fmt.Errorf("创建着色器文件 %s 失败：%w", base, err)
		}
		written, copyErr := io.Copy(dst, rc)
		closeErr := dst.Close()
		_ = rc.Close()
		if copyErr != nil || closeErr != nil {
			return 0, fmt.Errorf("写入着色器文件 %s 失败：%w", base, errors.Join(copyErr, closeErr))
		}
		if written == 0 {
			return 0, fmt.Errorf("着色器文件 %s 内容为空", base)
		}
		count++
	}
	if count == 0 {
		return 0, errors.New("着色器压缩包中未包含有效的 .glsl 文件")
	}
	return count, nil
}

// installLinuxLibmpv 在 Linux 桌面环境下通过 pkexec 调用发行版包管理器一键安装 libmpv。
// 因各发行版 glibc / FFmpeg / libplacebo ABI 差异大，直接复用系统仓库包是最稳定的方案。
func installLinuxLibmpv(ctx context.Context, onProgress func(stage string, pct int)) error {
	type pmCandidate struct {
		bin     string
		hint    string
		scripts []string
	}
	candidates := []pmCandidate{
		{
			bin:  "apt-get",
			hint: "sudo apt install -y libmpv2",
			scripts: []string{
				"apt-get update -qq && (apt-get install -y libmpv2 || apt-get install -y libmpv1)",
			},
		},
		{
			bin:     "pacman",
			hint:    "sudo pacman -S --needed mpv",
			scripts: []string{"pacman -S --noconfirm --needed mpv"},
		},
		{
			bin:     "dnf",
			hint:    "sudo dnf install -y mpv-libs",
			scripts: []string{"dnf install -y mpv-libs || dnf install -y mpv"},
		},
		{
			bin:     "zypper",
			hint:    "sudo zypper install -y libmpv2",
			scripts: []string{"zypper --non-interactive install libmpv2 || zypper --non-interactive install mpv"},
		},
	}

	var matched *pmCandidate
	for i := range candidates {
		if _, err := exec.LookPath(candidates[i].bin); err == nil {
			matched = &candidates[i]
			break
		}
	}
	if matched == nil {
		return errors.New("未识别到系统包管理器，请手动安装 libmpv2（或 mpv）后重试")
	}

	pkexecPath, err := exec.LookPath("pkexec")
	if err != nil {
		return fmt.Errorf("未检测到 pkexec 图形授权工具，请在终端执行：%s", matched.hint)
	}

	if onProgress != nil {
		onProgress(fmt.Sprintf("请在系统弹窗中授权安装 libmpv（%s）...", matched.bin), 15)
	}

	var lastOut string
	for _, script := range matched.scripts {
		cmd := exec.CommandContext(ctx, pkexecPath, "sh", "-c", script)
		out, runErr := cmd.CombinedOutput()
		if runErr == nil {
			if onProgress != nil {
				onProgress("系统 libmpv 安装完成，继续准备着色器与字体...", 60)
			}
			return nil
		}
		lastOut = strings.TrimSpace(string(out))
		if errors.Is(ctx.Err(), context.Canceled) {
			return context.Canceled
		}
	}

	if lastOut != "" {
		// 截取最后一行关键错误信息，避免弹窗过长
		lines := strings.Split(lastOut, "\n")
		tail := strings.TrimSpace(lines[len(lines)-1])
		return fmt.Errorf("安装 libmpv 失败（%s），请手动在终端执行：%s", tail, matched.hint)
	}
	return fmt.Errorf("未完成授权或安装失败，请手动在终端执行：%s", matched.hint)
}

func finalizeDarwinDylibs(libDir string) {
	if entries, err := os.ReadDir(libDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".dylib") {
				p := filepath.Join(libDir, e.Name())
				// 纯 Go 直接修补 Mach-O LC_RPATH 为 @loader_path，避免在未装 Xcode CLT 的 macOS 上因缺少 install_name_tool 而失败。
				_, _ = ensureDarwinDylibLoaderRpath(p)
				_ = exec.Command("/usr/bin/codesign", "--force", "--sign", "-", p).Run()
			}
		}
	}
	_ = exec.Command("/usr/bin/xattr", "-dr", "com.apple.quarantine", libDir).Run()
}

// GetAssetGuide 返回当前运行平台的播放内核、FFmpeg、着色器与兜底字体手动下载指引。
func GetAssetGuide(runtimeDir string) model.PlayerAssetGuide {
	ffmpegURL, ffprobeURL, ffmpegHint := ffmpegDownloadSpec(runtime.GOOS, runtime.GOARCH)
	guide := model.PlayerAssetGuide{
		OS:                runtime.GOOS,
		Arch:              runtime.GOARCH,
		RuntimeDir:        runtimeDir,
		FFmpegDownloadURL: ffmpegURL,
		FFmpegProbeURL:    ffprobeURL,
		FFmpegFileHint:    ffmpegHint,
		FFmpegAcceptHint:  "支持导入 ffmpeg / ffprobe 的 .zip 压缩包，或直接选择 ffmpeg 与 ffprobe 可执行文件",
		ShaderDownloadURL: anime4kReleaseURL,
		ShaderPageURL:     anime4kReleasePage,
		ShaderFileHint:    "Anime4K_v4.0.zip",
		ShaderAcceptHint:  "支持导入 Anime4K_v4.0.zip 压缩包或单个/多个 .glsl 文件",
		FontDownloadURL:   notoFontURL,
		FontFileHint:      notoFontFileName,
		FontAcceptHint:    "支持导入 .otf / .ttf / .ttc 字体文件或包含字体的 .zip 压缩包",
	}

	switch runtime.GOOS {
	case "darwin":
		archTag := "amd64"
		archLabel := "Intel (x64)"
		if runtime.GOARCH == "arm64" {
			archTag = "arm64"
			archLabel = "Apple Silicon (arm64)"
		}
		guide.PlatformLabel = "macOS · " + archLabel
		guide.LibmpvPageURL = mpvDarwinReleasePage
		guide.LibmpvFileHint = fmt.Sprintf("libmpv-libs_*_macos-%s-video-full.tar.gz", archTag)
		guide.LibmpvAcceptHint = "支持导入 .tar.gz / .zip 安装包，或直接导入 libmpv.2.dylib"
	case "windows":
		suffix := "libmpv-*-x86_64-w64-mingw32-gpl.zip"
		archLabel := "x64 (64位)"
		if runtime.GOARCH == "arm64" {
			suffix = "libmpv-*-aarch64-w64-mingw32-gpl.zip"
			archLabel = "ARM64"
		}
		guide.PlatformLabel = "Windows · " + archLabel
		guide.LibmpvPageURL = mpvGitReleasePage
		guide.LibmpvFileHint = suffix
		guide.LibmpvAcceptHint = "支持导入 .zip 安装包，或直接导入 libmpv-2.dll"
	case "linux":
		guide.PlatformLabel = fmt.Sprintf("Linux · %s", runtime.GOARCH)
		guide.LibmpvPageURL = "https://mpv.io/installation/"
		guide.LibmpvFileHint = "推荐通过系统包管理器安装 libmpv2（或 mpv）"
		guide.LibmpvLinuxCmd = detectLinuxInstallHint()
		guide.LibmpvAcceptHint = "也可导入本地 libmpv.so.2 / .tar.gz / .zip，或在自定义动态库路径中指定"
	default:
		guide.PlatformLabel = fmt.Sprintf("%s · %s", runtime.GOOS, runtime.GOARCH)
		guide.LibmpvPageURL = "https://mpv.io/installation/"
		guide.LibmpvFileHint = "请下载对应平台的 libmpv 动态库"
		guide.LibmpvAcceptHint = "支持导入 .tar.gz / .zip 压缩包或动态库文件"
	}
	return guide
}

func detectLinuxInstallHint() string {
	candidates := []struct {
		bin  string
		hint string
	}{
		{"apt-get", "sudo apt install -y libmpv2"},
		{"pacman", "sudo pacman -S --needed mpv"},
		{"dnf", "sudo dnf install -y mpv-libs"},
		{"zypper", "sudo zypper install -y libmpv2"},
	}
	for _, c := range candidates {
		if _, err := exec.LookPath(c.bin); err == nil {
			return c.hint
		}
	}
	return "sudo apt install -y libmpv2  # Debian/Ubuntu；Arch 请用 pacman -S mpv"
}

// ImportMPVRuntime 将用户手动下载的 libmpv 压缩包（.tar.gz/.tgz/.zip）或动态库文件导入到 runtimeDir/libmpv。
func ImportMPVRuntime(filePath, runtimeDir string) error {
	info, err := os.Stat(filePath)
	if err != nil {
		return fmt.Errorf("无法读取所选文件：%w", err)
	}
	if info.IsDir() {
		return errors.New("请选择压缩包（.tar.gz / .zip）或 libmpv 动态库文件，而非文件夹")
	}

	libDir := filepath.Join(runtimeDir, "libmpv")
	if err := os.MkdirAll(libDir, 0o700); err != nil {
		return err
	}

	lower := strings.ToLower(filepath.Base(filePath))
	switch {
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		if runtime.GOOS == "darwin" {
			if err := extractTarGzFlatDylibs(filePath, libDir); err != nil {
				return err
			}
		} else {
			if err := extractTarGz(filePath, libDir); err != nil {
				return err
			}
		}
	case strings.HasSuffix(lower, ".zip"):
		if err := extractRuntimeZip(filePath, libDir); err != nil {
			return err
		}
	case strings.HasSuffix(lower, ".dylib") || strings.HasSuffix(lower, ".dll") || strings.Contains(lower, ".so"):
		dst := filepath.Join(libDir, filepath.Base(filePath))
		if err := copyFile(filePath, dst, 0o755); err != nil {
			return fmt.Errorf("复制动态库失败：%w", err)
		}
	default:
		return errors.New("不支持的文件格式，请选择 .tar.gz、.zip 或动态库文件（.dylib / .dll / .so）")
	}

	if runtime.GOOS == "darwin" {
		finalizeDarwinDylibs(libDir)
	}
	return nil
}

// ImportShaders 将用户手动下载的 Anime4K .zip 压缩包或一个/多个 .glsl 文件导入到 shaderDir。
func ImportShaders(filePaths []string, shaderDir string) (int, error) {
	if len(filePaths) == 0 {
		return 0, errors.New("未选择任何文件")
	}
	if err := os.MkdirAll(shaderDir, 0o700); err != nil {
		return 0, err
	}

	total := 0
	for _, p := range filePaths {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(p))
		switch ext {
		case ".zip":
			cnt, err := extractGLSLFromZip(p, shaderDir)
			if err != nil {
				return total, err
			}
			total += cnt
		case ".glsl":
			dst := filepath.Join(shaderDir, filepath.Base(p))
			if err := copyFile(p, dst, 0o644); err != nil {
				return total, fmt.Errorf("复制着色器失败：%w", err)
			}
			total++
		}
	}
	if total == 0 {
		return 0, errors.New("所选文件中未找到有效的 .glsl 着色器文件，请确认选择的是 Anime4K_v4.0.zip 或 .glsl 文件")
	}
	return total, nil
}

// ImportFallbackFont 将用户手动下载的字体文件（.otf/.ttf/.ttc）或包含字体的 .zip 导入到 fontDir。
func ImportFallbackFont(filePath, fontDir string) (string, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return "", fmt.Errorf("无法读取所选字体文件：%w", err)
	}
	if info.IsDir() {
		return "", errors.New("请选择 .otf / .ttf / .ttc 字体文件或包含字体的 .zip 压缩包")
	}
	if err := os.MkdirAll(fontDir, 0o700); err != nil {
		return "", err
	}

	base := filepath.Base(filePath)
	ext := strings.ToLower(filepath.Ext(base))
	if ext == ".zip" {
		zr, err := zip.OpenReader(filePath)
		if err != nil {
			return "", fmt.Errorf("打开字体压缩包失败：%w", err)
		}
		defer zr.Close()

		var imported string
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			fbase := filepath.Base(f.Name)
			if !isFontFileName(fbase) {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				continue
			}
			dstPath := filepath.Join(fontDir, fbase)
			dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				_ = rc.Close()
				return "", err
			}
			_, copyErr := io.Copy(dst, rc)
			_ = dst.Close()
			_ = rc.Close()
			if copyErr != nil {
				return "", copyErr
			}
			if imported == "" {
				imported = fbase
			}
		}
		if imported == "" {
			return "", errors.New("压缩包中未找到 .otf / .ttf / .ttc 字体文件")
		}
		return imported, nil
	}

	if !isFontFileName(base) {
		return "", errors.New("不支持的字体格式，请选择 .otf、.ttf、.ttc 或包含字体的 .zip 文件")
	}
	if err := validateFontFile(filePath); err != nil {
		return "", err
	}
	dst := filepath.Join(fontDir, base)
	if err := copyFile(filePath, dst, 0o644); err != nil {
		return "", fmt.Errorf("复制字体文件失败：%w", err)
	}
	return base, nil
}

// ffmpegDownloadSpec 返回当前平台的 FFmpeg / ffprobe 静态包直链（macOS/Linux 使用独立静态构建站，不走 GitHub API）。
func ffmpegDownloadSpec(goos, goarch string) (ffmpegURL, ffprobeURL, fileHint string) {
	switch goos {
	case "darwin":
		arch := "amd64"
		if goarch == "arm64" {
			arch = "arm64"
		}
		base := fmt.Sprintf("https://ffmpeg.martin-riedl.de/redirect/latest/macos/%s/release", arch)
		return base + "/ffmpeg.zip", base + "/ffprobe.zip", fmt.Sprintf("macos-%s ffmpeg.zip + ffprobe.zip", arch)
	case "linux":
		arch := "amd64"
		if goarch == "arm64" {
			arch = "arm64"
		}
		base := fmt.Sprintf("https://ffmpeg.martin-riedl.de/redirect/latest/linux/%s/release", arch)
		return base + "/ffmpeg.zip", base + "/ffprobe.zip", fmt.Sprintf("linux-%s ffmpeg.zip + ffprobe.zip", arch)
	case "windows":
		if goarch == "arm64" {
			return ffmpegWinARM64URL, "", "ffmpeg-master-latest-winarm64-gpl.zip"
		}
		return ffmpegWin64URL, "", "ffmpeg-master-latest-win64-gpl.zip"
	default:
		return "", "", ""
	}
}

// DownloadFFmpeg 下载并验证当前平台的 FFmpeg 与 ffprobe 静态可执行文件至 runtimeDir/ffmpeg（临时目录校验后原子替换）。
func DownloadFFmpeg(ctx context.Context, runtimeDir string, onProgress func(stage string, pct int)) error {
	ffmpegURL, ffprobeURL, _ := ffmpegDownloadSpec(runtime.GOOS, runtime.GOARCH)
	if ffmpegURL == "" {
		return fmt.Errorf("暂不支持自动下载 %s/%s 平台的 FFmpeg", runtime.GOOS, runtime.GOARCH)
	}
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return err
	}
	stageDir, err := os.MkdirTemp(runtimeDir, ".ffmpeg-stage-")
	if err != nil {
		return fmt.Errorf("创建 FFmpeg 临时目录失败：%w", err)
	}
	stageMoved := false
	defer func() {
		if !stageMoved {
			_ = os.RemoveAll(stageDir)
		}
	}()

	client := netproxy.SharedHTTPClient(false, 10*time.Minute)
	if ffprobeURL == "" {
		// Windows 单包同时包含 ffmpeg.exe 与 ffprobe.exe
		tmpZip := filepath.Join(runtimeDir, fmt.Sprintf(".ffmpeg-%d.zip.tmp", time.Now().UnixNano()))
		defer os.Remove(tmpZip)
		if onProgress != nil {
			onProgress("正在下载 FFmpeg 媒体组件...", 5)
		}
		if err := downloadFileVerified(ctx, client, ffmpegURL, tmpZip, 0, "", "正在下载 FFmpeg", 5, 80, onProgress); err != nil {
			return fmt.Errorf("下载 FFmpeg 失败：%w", err)
		}
		if onProgress != nil {
			onProgress("正在解压并校验 FFmpeg...", 88)
		}
		if err := extractFFmpegFromZip(tmpZip, stageDir); err != nil {
			return err
		}
	} else {
		// macOS / Linux 分别下载 ffmpeg.zip 与 ffprobe.zip（单包体积更小、无需解压无关工具）
		tmpFF := filepath.Join(runtimeDir, fmt.Sprintf(".ffmpeg-%d.zip.tmp", time.Now().UnixNano()))
		tmpFP := filepath.Join(runtimeDir, fmt.Sprintf(".ffprobe-%d.zip.tmp", time.Now().UnixNano()))
		defer os.Remove(tmpFF)
		defer os.Remove(tmpFP)

		if onProgress != nil {
			onProgress("正在下载 FFmpeg...", 5)
		}
		if err := downloadFileVerified(ctx, client, ffmpegURL, tmpFF, 0, "", "正在下载 FFmpeg", 5, 45, onProgress); err != nil {
			return fmt.Errorf("下载 FFmpeg 失败：%w", err)
		}
		if onProgress != nil {
			onProgress("正在下载 ffprobe...", 52)
		}
		if err := downloadFileVerified(ctx, client, ffprobeURL, tmpFP, 0, "", "正在下载 ffprobe", 52, 35, onProgress); err != nil {
			return fmt.Errorf("下载 ffprobe 失败：%w", err)
		}
		if onProgress != nil {
			onProgress("正在解压并校验 FFmpeg 与 ffprobe...", 90)
		}
		if err := extractFFmpegFromZip(tmpFF, stageDir); err != nil {
			return err
		}
		if err := extractFFmpegFromZip(tmpFP, stageDir); err != nil {
			return err
		}
	}

	if err := finalizeAndVerifyFFmpegDir(ctx, stageDir); err != nil {
		return err
	}
	targetDir := filepath.Join(runtimeDir, "ffmpeg")
	_, cleanupBackup, err := swapDirectoryAtomic(stageDir, targetDir)
	if err != nil {
		return fmt.Errorf("安装 FFmpeg 目录失败：%w", err)
	}
	stageMoved = true
	cleanupBackup()
	SetBundledFFmpegDir(targetDir)
	if onProgress != nil {
		onProgress("FFmpeg 媒体组件已就绪", 100)
	}
	return nil
}

// ImportFFmpeg 将用户手动下载的 FFmpeg / ffprobe 压缩包或可执行文件导入至 runtimeDir/ffmpeg 并执行自检。
func ImportFFmpeg(filePaths []string, runtimeDir string) error {
	if len(filePaths) == 0 {
		return errors.New("未选择任何文件")
	}
	targetDir := filepath.Join(runtimeDir, "ffmpeg")
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return err
	}
	imported := 0
	for _, p := range filePaths {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		base := strings.ToLower(filepath.Base(p))
		switch {
		case strings.HasSuffix(base, ".zip"):
			if err := extractFFmpegFromZip(p, targetDir); err != nil {
				return err
			}
			imported++
		case base == "ffmpeg" || base == "ffmpeg.exe" || base == "ffprobe" || base == "ffprobe.exe":
			dst := filepath.Join(targetDir, filepath.Base(p))
			if err := copyFile(p, dst, 0o755); err != nil {
				return fmt.Errorf("复制 %s 失败：%w", filepath.Base(p), err)
			}
			imported++
		}
	}
	if imported == 0 {
		return errors.New("未找到有效的 FFmpeg / ffprobe 压缩包或可执行文件")
	}
	if err := finalizeAndVerifyFFmpegDir(context.Background(), targetDir); err != nil {
		return err
	}
	SetBundledFFmpegDir(targetDir)
	return nil
}

func extractFFmpegFromZip(zipPath, targetDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("解压 FFmpeg 压缩包失败：%w", err)
	}
	defer zr.Close()

	extracted := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(f.Name)
		lower := strings.ToLower(base)
		if lower != "ffmpeg" && lower != "ffmpeg.exe" && lower != "ffprobe" && lower != "ffprobe.exe" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("读取 %s 失败：%w", base, err)
		}
		dstPath := filepath.Join(targetDir, base)
		_ = os.Remove(dstPath)
		dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			_ = rc.Close()
			return err
		}
		written, copyErr := io.Copy(dst, rc)
		closeErr := dst.Close()
		_ = rc.Close()
		if copyErr != nil || closeErr != nil || written == 0 {
			return fmt.Errorf("写入 %s 失败或文件为空：%w", base, errors.Join(copyErr, closeErr))
		}
		extracted++
	}
	if extracted == 0 {
		return errors.New("压缩包中未找到 ffmpeg 或 ffprobe 可执行文件")
	}
	return nil
}

func finalizeAndVerifyFFmpegDir(ctx context.Context, dir string) error {
	if runtime.GOOS == "darwin" {
		_ = exec.Command("/usr/bin/xattr", "-dr", "com.apple.quarantine", dir).Run()
	}
	binName := func(base string) string {
		if runtime.GOOS == "windows" {
			return base + ".exe"
		}
		return base
	}
	ffPath := filepath.Join(dir, binName("ffmpeg"))
	fpPath := filepath.Join(dir, binName("ffprobe"))
	var found int
	for _, p := range []string{ffPath, fpPath} {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() || info.Size() == 0 {
			continue
		}
		if runtime.GOOS != "windows" {
			_ = os.Chmod(p, 0o755)
		}
		if runtime.GOOS == "darwin" {
			_ = exec.Command("/usr/bin/codesign", "--force", "--sign", "-", p).Run()
		}
		checkCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		out, err := exec.CommandContext(checkCtx, p, "-version").CombinedOutput()
		cancel()
		if err != nil {
			return fmt.Errorf("%s 可执行自检失败：%w（%s）", filepath.Base(p), err, strings.TrimSpace(string(out)))
		}
		found++
	}
	if found == 0 {
		return errors.New("未找到可执行的 ffmpeg / ffprobe 文件")
	}
	return nil
}

func copyFile(src, dst string, perm os.FileMode) error {
	if filepath.Clean(src) == filepath.Clean(dst) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	_ = os.Remove(dst)
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

// downloadSpeedTracker 按 250ms 窗口计算平滑下载速率，避免高频回调刷屏与速率跳变。
type downloadSpeedTracker struct {
	startTime  time.Time
	lastTime   time.Time
	lastBytes  int64
	lastEmitAt time.Time
	emaSpeed   float64
}

func newDownloadSpeedTracker() *downloadSpeedTracker {
	now := time.Now()
	return &downloadSpeedTracker{
		startTime: now,
		lastTime:  now,
	}
}

func (t *downloadSpeedTracker) sample(downloaded int64) (string, bool) {
	now := time.Now()
	if !t.lastEmitAt.IsZero() && now.Sub(t.lastEmitAt) < 250*time.Millisecond {
		return "", false
	}
	dt := now.Sub(t.lastTime).Seconds()
	var inst float64
	if dt > 0.05 {
		inst = float64(downloaded-t.lastBytes) / dt
		t.lastTime = now
		t.lastBytes = downloaded
	} else if totalDt := now.Sub(t.startTime).Seconds(); totalDt > 0 {
		inst = float64(downloaded) / totalDt
	}
	if t.emaSpeed <= 0 {
		t.emaSpeed = inst
	} else if inst >= 0 {
		t.emaSpeed = t.emaSpeed*0.6 + inst*0.4
	}
	t.lastEmitAt = now
	return formatBytesSpeed(t.emaSpeed), true
}

func formatBytesSpeed(bytesPerSec float64) string {
	if bytesPerSec < 1024 {
		return fmt.Sprintf("%.0f B/s", bytesPerSec)
	}
	kb := bytesPerSec / 1024
	if kb < 1024 {
		return fmt.Sprintf("%.0f KB/s", kb)
	}
	return fmt.Sprintf("%.1f MB/s", kb/1024)
}

func formatDownloadProgress(label string, downloaded, total int64, speed string) string {
	if total > 0 {
		if speed != "" {
			return fmt.Sprintf("%s（%.1f / %.1f MB · %s）...", label, float64(downloaded)/1048576, float64(total)/1048576, speed)
		}
		return fmt.Sprintf("%s（%.1f / %.1f MB）...", label, float64(downloaded)/1048576, float64(total)/1048576)
	}
	if speed != "" {
		return fmt.Sprintf("%s（%.1f MB · %s）...", label, float64(downloaded)/1048576, speed)
	}
	return fmt.Sprintf("%s（%.1f MB）...", label, float64(downloaded)/1048576)
}
