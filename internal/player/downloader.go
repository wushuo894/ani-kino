package player

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

const (
	mpvDarwinBuildAPI = "https://api.github.com/repos/media-kit/libmpv-darwin-build/releases/latest"
	mpvGitReleaseAPI  = "https://api.github.com/repos/mpv-player/mpv/releases/tags/git-release"
	anime4kReleaseURL = "https://github.com/bloc97/Anime4K/releases/download/v4.0.1/Anime4K_v4.0.zip"
	notoFontURL       = "https://github.com/notofonts/noto-cjk/raw/main/Sans/OTF/SimplifiedChinese/NotoSansCJKsc-Medium.otf"
	notoFontFileName  = "NotoSansCJKsc-Medium.otf"
)

// DownloadMPVRuntime 自动下载对应平台的同进程 libmpv 动态库并解压到 runtimeDir/libmpv。
func DownloadMPVRuntime(ctx context.Context, runtimeDir, proxyURL string, onProgress func(stage string, pct int)) error {
	if runtime.GOOS == "linux" {
		return installLinuxLibmpv(ctx, onProgress)
	}
	libDir := filepath.Join(runtimeDir, "libmpv")
	if err := os.MkdirAll(libDir, 0o700); err != nil {
		return err
	}
	if onProgress != nil {
		onProgress("正在获取 libmpv 动态库发布信息...", 3)
	}

	client := buildHTTPClient(proxyURL)
	assetName, downloadURL, err := resolveMPVAssetURL(ctx, client)
	if err != nil {
		return err
	}

	if onProgress != nil {
		onProgress("正在下载 "+assetName+"...", 8)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下载 libmpv 动态库失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 libmpv 动态库返回异常状态码：%d", resp.StatusCode)
	}

	tmpFile := filepath.Join(libDir, ".libmpv-pkg.tmp")
	out, err := os.Create(tmpFile)
	if err != nil {
		return err
	}

	total := resp.ContentLength
	var downloaded int64
	buf := make([]byte, 64*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := out.Write(buf[:n]); writeErr != nil {
				_ = out.Close()
				_ = os.Remove(tmpFile)
				return writeErr
			}
			downloaded += int64(n)
			if total > 0 && onProgress != nil {
				pct := 8 + int(downloaded*48/total)
				onProgress(fmt.Sprintf("正在下载 libmpv（%.1f / %.1f MB）...", float64(downloaded)/1048576, float64(total)/1048576), pct)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = out.Close()
			_ = os.Remove(tmpFile)
			return readErr
		}
	}
	_ = out.Close()
	defer os.Remove(tmpFile)

	if onProgress != nil {
		onProgress("正在解压并配置 libmpv 动态库...", 58)
	}
	if strings.HasSuffix(strings.ToLower(assetName), ".tar.gz") {
		if err := extractTarGzFlatDylibs(tmpFile, libDir); err != nil {
			return err
		}
	} else {
		if err := extractRuntimeZip(tmpFile, libDir); err != nil {
			return err
		}
	}

	// macOS 为所有 .dylib 补齐 @loader_path rpath 并 ad-hoc 重签名、清除隔离属性
	if runtime.GOOS == "darwin" {
		if entries, err := os.ReadDir(libDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".dylib") {
					p := filepath.Join(libDir, e.Name())
					_ = exec.Command("install_name_tool", "-add_rpath", "@loader_path", p).Run()
					_ = exec.Command("codesign", "--force", "--sign", "-", p).Run()
				}
			}
		}
		_ = exec.Command("xattr", "-dr", "com.apple.quarantine", libDir).Run()
	}

	if onProgress != nil {
		onProgress("libmpv 内核已就绪", 65)
	}
	return nil
}

func resolveMPVAssetURL(ctx context.Context, client *http.Client) (string, string, error) {
	apiURL := mpvGitReleaseAPI
	if runtime.GOOS == "darwin" {
		apiURL = mpvDarwinBuildAPI
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("查询 libmpv 发布信息失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("查询 libmpv 发布信息返回异常状态码：%d", resp.StatusCode)
	}

	var release struct {
		Assets []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return "", "", fmt.Errorf("解析发布资产列表失败：%w", err)
	}

	switch runtime.GOOS {
	case "darwin":
		archTag := "amd64"
		if runtime.GOARCH == "arm64" {
			archTag = "arm64"
		}
		wantSuffix := fmt.Sprintf("_macos-%s-video-full.tar.gz", archTag)
		for _, asset := range release.Assets {
			if strings.HasPrefix(asset.Name, "libmpv-libs_") && strings.HasSuffix(asset.Name, wantSuffix) {
				return asset.Name, asset.BrowserDownloadURL, nil
			}
		}
	case "windows":
		suffix := "-x86_64-w64-mingw32-gpl.zip"
		if runtime.GOARCH == "arm64" {
			suffix = "-aarch64-w64-mingw32-gpl.zip"
		}
		for _, asset := range release.Assets {
			lower := strings.ToLower(asset.Name)
			if strings.HasPrefix(lower, "libmpv-") && strings.HasSuffix(lower, suffix) {
				return asset.Name, asset.BrowserDownloadURL, nil
			}
		}
	default:
		return "", "", errors.New("当前平台暂不支持自动下载预编译 libmpv，请在设置中手动指定路径")
	}
	return "", "", fmt.Errorf("未找到适配 %s/%s 的 libmpv 动态库包", runtime.GOOS, runtime.GOARCH)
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

// HasFallbackFont 检查思源黑体兜底字体是否已安装。
func HasFallbackFont(fontDir string) bool {
	info, err := os.Stat(filepath.Join(fontDir, notoFontFileName))
	return err == nil && !info.IsDir() && info.Size() > 1024*1024
}

// DownloadFallbackFont 自动下载开源思源黑体作为 ASS 字幕缺字兜底字体。
func DownloadFallbackFont(ctx context.Context, fontDir, proxyURL string, onProgress func(stage string, pct int)) error {
	if HasFallbackFont(fontDir) {
		return nil
	}
	if err := os.MkdirAll(fontDir, 0o700); err != nil {
		return err
	}
	if onProgress != nil {
		onProgress("正在下载思源黑体兜底字体...", 82)
	}
	client := buildHTTPClient(proxyURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, notoFontURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下载兜底字体失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载兜底字体返回异常状态码：%d", resp.StatusCode)
	}

	tmpPath := filepath.Join(fontDir, "."+notoFontFileName+".tmp")
	out, err := os.Create(tmpPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	_ = out.Close()
	return os.Rename(tmpPath, filepath.Join(fontDir, notoFontFileName))
}

// DownloadShaders 自动下载并解压 Anime4K GLSL 超分着色器包到指定目录。
func DownloadShaders(ctx context.Context, shaderDir, proxyURL string, onProgress func(stage string, pct int)) (int, error) {
	if onProgress != nil {
		onProgress("正在下载 Anime4K 超分着色器包...", 10)
	}
	client := buildHTTPClient(proxyURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, anime4kReleaseURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("下载着色器包失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("下载着色器包返回异常状态码：%d", resp.StatusCode)
	}

	tmpZip := filepath.Join(shaderDir, ".anime4k.zip.tmp")
	out, err := os.Create(tmpZip)
	if err != nil {
		return 0, err
	}

	total := resp.ContentLength
	var downloaded int64
	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := out.Write(buf[:n]); writeErr != nil {
				_ = out.Close()
				_ = os.Remove(tmpZip)
				return 0, writeErr
			}
			downloaded += int64(n)
			if total > 0 && onProgress != nil {
				pct := 10 + int(downloaded*70/total)
				onProgress("正在下载 Anime4K 超分着色器包...", pct)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = out.Close()
			_ = os.Remove(tmpZip)
			return 0, readErr
		}
	}
	_ = out.Close()
	defer os.Remove(tmpZip)

	if onProgress != nil {
		onProgress("正在解压 GLSL 着色器文件...", 85)
	}
	count, err := extractGLSLFromZip(tmpZip, shaderDir)
	if err != nil {
		return 0, err
	}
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
			continue
		}
		dstPath := filepath.Join(targetDir, base)
		dst, err := os.Create(dstPath)
		if err != nil {
			_ = rc.Close()
			continue
		}
		_, copyErr := io.Copy(dst, rc)
		_ = dst.Close()
		_ = rc.Close()
		if copyErr == nil {
			count++
		}
	}
	return count, nil
}

func buildHTTPClient(proxyURL string) *http.Client {
	tr := &http.Transport{
		Proxy: netproxy.ProxyFunc(proxyURL),
	}
	return &http.Client{
		Transport: tr,
		Timeout:   5 * time.Minute,
	}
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
