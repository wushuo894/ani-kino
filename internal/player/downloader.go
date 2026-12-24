package player

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const (
	anime4kReleaseURL = "https://github.com/bloc97/Anime4K/releases/download/v4.0.1/Anime4K_v4.0.zip"
	notoFontURL       = "https://github.com/notofonts/noto-cjk/raw/main/Sans/OTF/SimplifiedChinese/NotoSansCJKsc-Medium.otf"
	notoFontFileName  = "NotoSansCJKsc-Medium.otf"
)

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
		Proxy: http.ProxyFromEnvironment,
	}
	if strings.TrimSpace(proxyURL) != "" {
		if parsed, err := url.Parse(strings.TrimSpace(proxyURL)); err == nil {
			tr.Proxy = http.ProxyURL(parsed)
		}
	}
	return &http.Client{
		Transport: tr,
		Timeout:   5 * time.Minute,
	}
}
