package player

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGetAssetGuide(t *testing.T) {
	guide := GetAssetGuide("/tmp/runtime")
	if guide.OS == "" || guide.Arch == "" || guide.PlatformLabel == "" {
		t.Fatalf("平台信息缺失: %+v", guide)
	}
	if guide.LibmpvPageURL == "" || guide.ShaderDownloadURL == "" || guide.FontDownloadURL == "" {
		t.Fatalf("下载指引链接缺失: %+v", guide)
	}
}

func TestImportShadersZipAndSingleGLSL(t *testing.T) {
	tmp := t.TempDir()
	shaderDir := filepath.Join(tmp, "shaders")

	// 1. 构造一个包含 2 个 .glsl 和 1 个无关文件的 zip
	zipPath := filepath.Join(tmp, "Anime4K_v4.0.zip")
	if err := writeTestZip(zipPath, map[string][]byte{
		"Anime4K/Anime4K_Clamp_Highlights.glsl": []byte("// glsl 1"),
		"Anime4K/Anime4K_Restore_CNN_M.glsl":    []byte("// glsl 2"),
		"Anime4K/README.md":                     []byte("readme"),
	}); err != nil {
		t.Fatal(err)
	}

	cnt, err := ImportShaders([]string{zipPath}, shaderDir)
	if err != nil {
		t.Fatalf("导入 zip 着色器失败: %v", err)
	}
	if cnt != 2 {
		t.Fatalf("期望导入 2 个 glsl，实际 %d", cnt)
	}

	// 2. 再单独导入一个 .glsl
	single := filepath.Join(tmp, "Custom_Upscale.glsl")
	if err := os.WriteFile(single, []byte("// custom"), 0o644); err != nil {
		t.Fatal(err)
	}
	cnt, err = ImportShaders([]string{single}, shaderDir)
	if err != nil || cnt != 1 {
		t.Fatalf("单独导入 glsl 失败: cnt=%d err=%v", cnt, err)
	}
	if got := CountInstalledShaders(shaderDir); got != 3 {
		t.Fatalf("期望总计 3 个 glsl，实际 %d", got)
	}
}

func TestImportFallbackFontAndDetection(t *testing.T) {
	tmp := t.TempDir()
	fontDir := filepath.Join(tmp, "fonts")

	if HasFallbackFont(fontDir) {
		t.Fatal("空目录不应判定为已安装字体")
	}

	// 过小文件应被拒绝
	tinyFont := filepath.Join(tmp, "tiny.otf")
	if err := os.WriteFile(tinyFont, []byte("small"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportFallbackFont(tinyFont, fontDir); err == nil {
		t.Fatal("过小字体文件应返回错误")
	}

	// 伪造 HTML 错误页（即使大于 100KB）应被字体魔数校验拒绝
	htmlFakeFont := filepath.Join(tmp, "error-page.otf")
	htmlBody := append([]byte("<!DOCTYPE html><html>502 Bad Gateway</html>"), bytes.Repeat([]byte(" "), 128*1024)...)
	if err := os.WriteFile(htmlFakeFont, htmlBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportFallbackFont(htmlFakeFont, fontDir); err == nil {
		t.Fatal("HTML 错误页冒充的字体文件应被魔数校验拒绝")
	}

	// 正常大小且带 TrueType 文件头的 .ttf 字体应导入成功并被 HasFallbackFont 识别
	goodFont := filepath.Join(tmp, "CustomCJK.ttf")
	ttfData := append([]byte{0x00, 0x01, 0x00, 0x00}, bytes.Repeat([]byte{0x41}, 128*1024)...)
	if err := os.WriteFile(goodFont, ttfData, 0o644); err != nil {
		t.Fatal(err)
	}
	name, err := ImportFallbackFont(goodFont, fontDir)
	if err != nil {
		t.Fatalf("导入 ttf 字体失败: %v", err)
	}
	if name != "CustomCJK.ttf" {
		t.Fatalf("期望返回 CustomCJK.ttf，实际 %s", name)
	}
	if !HasFallbackFont(fontDir) {
		t.Fatal("导入自定义 ttf 后 HasFallbackFont 应返回 true")
	}

	// 包含 .otf（OTTO 魔数）的 zip 也应能导入
	fontDir2 := filepath.Join(tmp, "fonts2")
	zipFont := filepath.Join(tmp, "noto.zip")
	otfData := append([]byte("OTTO"), bytes.Repeat([]byte{0x42}, 150*1024)...)
	if err := writeTestZip(zipFont, map[string][]byte{
		"sub/NotoSansCJKsc-Medium.otf": otfData,
	}); err != nil {
		t.Fatal(err)
	}
	name2, err := ImportFallbackFont(zipFont, fontDir2)
	if err != nil || name2 != "NotoSansCJKsc-Medium.otf" {
		t.Fatalf("导入 zip 字体失败: name=%s err=%v", name2, err)
	}
	if !HasFallbackFont(fontDir2) {
		t.Fatal("导入 zip 字体后 HasFallbackFont 应返回 true")
	}
}

func TestImportMPVRuntimeFormats(t *testing.T) {
	tmp := t.TempDir()
	runtimeDir := filepath.Join(tmp, "runtime")

	// 1. 不支持的格式应拒绝
	badFile := filepath.Join(tmp, "readme.txt")
	_ = os.WriteFile(badFile, []byte("hello"), 0o644)
	if err := ImportMPVRuntime(badFile, runtimeDir); err == nil {
		t.Fatal("不支持的格式应返回错误")
	}

	// 2. .tar.gz 解压
	tgzPath := filepath.Join(tmp, "libmpv-libs.tar.gz")
	if err := writeTestTarGz(tgzPath, map[string][]byte{
		"lib/libmpv.2.dylib": []byte("fake-dylib"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := ImportMPVRuntime(tgzPath, runtimeDir); err != nil {
		t.Fatalf("导入 tar.gz 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtimeDir, "libmpv", "libmpv.2.dylib")); err != nil {
		t.Fatalf("未找到解压后的 libmpv.2.dylib: %v", err)
	}

	// 3. 单个 .dll 复制
	dllPath := filepath.Join(tmp, "libmpv-2.dll")
	_ = os.WriteFile(dllPath, []byte("fake-dll"), 0o644)
	if err := ImportMPVRuntime(dllPath, runtimeDir); err != nil {
		t.Fatalf("导入单个 dll 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtimeDir, "libmpv", "libmpv-2.dll")); err != nil {
		t.Fatalf("未找到复制后的 libmpv-2.dll: %v", err)
	}
}

func writeTestZip(path string, files map[string][]byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	return zw.Close()
}

func writeTestTarGz(path string, files map[string][]byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gzw := gzip.NewWriter(f)
	tw := tar.NewWriter(gzw)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(data)),
		}); err != nil {
			return err
		}
		if _, err := tw.Write(data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gzw.Close()
}

func TestDownloadFileVerified(t *testing.T) {
	payload := bytes.Repeat([]byte("AniKino-Payload-"), 2048) // 32 KiB
	sum := sha256.Sum256(payload)
	goodHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			_, _ = w.Write(payload)
		case "/truncated":
			// 声明 32 KiB 但只写出 128 字节模拟半路断流截断
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			_, _ = w.Write(payload[:128])
		case "/ratelimit":
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	ctx := context.Background()

	// 1. 正常下载 + 动态 SHA-256 校验通过
	okDst := filepath.Join(tmp, "ok.bin")
	if err := downloadFileVerified(ctx, srv.Client(), srv.URL+"/ok", okDst, int64(len(payload)), goodHex, "测试下载", 0, 100, nil); err != nil {
		t.Fatalf("正常下载校验应通过，但失败: %v", err)
	}

	// 2. 动态 SHA-256 不匹配应拒绝并删除临时文件
	badHashDst := filepath.Join(tmp, "badhash.bin")
	badHex := strings.Repeat("0", 64)
	if err := downloadFileVerified(ctx, srv.Client(), srv.URL+"/ok", badHashDst, int64(len(payload)), badHex, "测试下载", 0, 100, nil); err == nil {
		t.Fatal("SHA-256 不匹配应返回错误")
	}
	if _, err := os.Stat(badHashDst); !os.IsNotExist(err) {
		t.Fatalf("校验失败后临时文件应被清理，err=%v", err)
	}

	// 3. Content-Length 截断应拒绝并清理临时文件
	truncDst := filepath.Join(tmp, "trunc.bin")
	if err := downloadFileVerified(ctx, srv.Client(), srv.URL+"/truncated", truncDst, 0, "", "测试下载", 0, 100, nil); err == nil {
		t.Fatal("Content-Length 截断应返回错误")
	}
	if _, err := os.Stat(truncDst); !os.IsNotExist(err) {
		t.Fatalf("截断失败后临时文件应被清理，err=%v", err)
	}

	// 4. 429 限流应给出明确流控提示
	rlDst := filepath.Join(tmp, "rl.bin")
	err := downloadFileVerified(ctx, srv.Client(), srv.URL+"/ratelimit", rlDst, 0, "", "测试下载", 0, 100, nil)
	if err == nil || !strings.Contains(err.Error(), "流控") {
		t.Fatalf("429 应返回明确流控提示，实际: %v", err)
	}
}

func TestResolveMPVAssetAPIDigestAndWebFallback(t *testing.T) {
	wantDigestHex := strings.Repeat("a", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api-ok":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"assets":[{"name":"libmpv-libs_1.0_macos-arm64-video-full.tar.gz","browser_download_url":"https://example.com/libmpv.tar.gz","size":123456,"digest":"sha256:%s"}]}`, wantDigestHex)
		case "/api-403":
			w.WriteHeader(http.StatusForbidden)
		case "/" + mpvDarwinRepoPath + "/releases/latest":
			http.Redirect(w, r, "/"+mpvDarwinRepoPath+"/releases/tag/v1.2.3", http.StatusFound)
		case "/" + mpvDarwinRepoPath + "/releases/tag/v1.2.3":
			w.WriteHeader(http.StatusOK)
		case "/" + mpvDarwinRepoPath + "/releases/expanded_assets/v1.2.3":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<ul><li><a href="/%s/releases/download/v1.2.3/libmpv-libs_1.2.3_macos-arm64-video-full.tar.gz">download</a></li></ul>`, mpvDarwinRepoPath)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()

	// 1. API 正常返回时提取动态 digest 与 size
	info, rateLimited, err := resolveMPVAssetFromAPI(ctx, srv.Client(), srv.URL+"/api-ok", "darwin", "arm64")
	if err != nil || rateLimited {
		t.Fatalf("API 正常解析失败: rateLimited=%v err=%v", rateLimited, err)
	}
	if info.SHA256 != wantDigestHex || info.Size != 123456 || info.FromWebFallback {
		t.Fatalf("API 解析结果不符: %+v", info)
	}

	// 2. API 返回 403 标记流控，切换网页端解析（跳过 SHA-256）
	_, rateLimited, err = resolveMPVAssetFromAPI(ctx, srv.Client(), srv.URL+"/api-403", "darwin", "arm64")
	if err == nil || !rateLimited {
		t.Fatalf("403 应识别为流控，got rateLimited=%v err=%v", rateLimited, err)
	}
	webInfo, err := resolveMPVAssetFromWeb(ctx, srv.Client(), srv.URL, "darwin", "arm64")
	if err != nil {
		t.Fatalf("网页端降级解析失败: %v", err)
	}
	if !webInfo.FromWebFallback || webInfo.SHA256 != "" || !strings.HasSuffix(webInfo.URL, "libmpv-libs_1.2.3_macos-arm64-video-full.tar.gz") {
		t.Fatalf("网页端降级结果不符: %+v", webInfo)
	}
}

// TestSwapDirectoryAtomicRollbackAndEmptyShaderZip 验证取消后仍能回滚，并拒绝空着色器包。
func TestSwapDirectoryAtomicRollbackAndEmptyShaderZip(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "libmpv")
	stage := filepath.Join(tmp, ".libmpv-stage")
	_ = os.MkdirAll(target, 0o700)
	_ = os.MkdirAll(stage, 0o700)
	_ = os.WriteFile(filepath.Join(target, "old.dylib"), []byte("old-ok"), 0o644)
	_ = os.WriteFile(filepath.Join(stage, "new.dylib"), []byte("new-bad"), 0o644)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rollback, _, err := swapDirectoryAtomic(ctx, stage, target)
	if err != nil {
		t.Fatalf("swapDirectoryAtomic 失败: %v", err)
	}
	// 模拟 dlopen 自检失败，此时即使外层请求已取消也要恢复旧目录。
	cancel()
	if err := rollback(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(target, "old.dylib"))
	if err != nil || string(data) != "old-ok" {
		t.Fatalf("回滚后旧目录应完整保留，data=%q err=%v", string(data), err)
	}

	// 空着色器 zip 应报错拒绝
	emptyZip := filepath.Join(tmp, "empty.zip")
	if err := writeTestZip(emptyZip, map[string][]byte{"README.md": []byte("no glsl")}); err != nil {
		t.Fatal(err)
	}
	if _, err := extractGLSLFromZip(emptyZip, filepath.Join(tmp, "shaders")); err == nil {
		t.Fatal("不包含 .glsl 的着色器压缩包应返回错误")
	}
}

func TestFFmpegDownloadSpecAndBundledDiscovery(t *testing.T) {
	// 1. 验证各主流平台均有有效直链
	for _, tc := range [][2]string{{"darwin", "arm64"}, {"darwin", "amd64"}, {"windows", "amd64"}, {"windows", "arm64"}, {"linux", "amd64"}, {"linux", "arm64"}} {
		ff, fp, hint := ffmpegDownloadSpec(tc[0], tc[1])
		if ff == "" || hint == "" {
			t.Fatalf("ffmpegDownloadSpec(%s/%s) 返回空直链: ff=%q fp=%q hint=%q", tc[0], tc[1], ff, fp, hint)
		}
		if tc[0] != "windows" && fp == "" {
			t.Fatalf("非 Windows 平台应同时提供 ffprobe 直链: %s/%s", tc[0], tc[1])
		}
	}

	// 2. 验证从 zip 解压 ffmpeg/ffprobe 与内置目录优先发现
	tmp := t.TempDir()
	ffDir := filepath.Join(tmp, "ffmpeg")
	_ = os.MkdirAll(ffDir, 0o700)
	zipPath := filepath.Join(tmp, "ffmpeg-bundle.zip")
	if err := writeTestZip(zipPath, map[string][]byte{
		"bin/ffmpeg":  []byte("#!/bin/sh\necho ffmpeg\n"),
		"bin/ffprobe": []byte("#!/bin/sh\necho ffprobe\n"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := extractFFmpegFromZip(zipPath, ffDir); err != nil {
		t.Fatalf("extractFFmpegFromZip 失败: %v", err)
	}
	prevDir := getBundledFFmpegDir()
	SetBundledFFmpegDir(ffDir)
	defer SetBundledFFmpegDir(prevDir)
	if got := FindFFmpegBinary(); got != filepath.Join(ffDir, "ffmpeg") {
		t.Fatalf("FindFFmpegBinary 应优先命中内置目录，got=%q", got)
	}
	if got := FindFFprobeBinary(); got != filepath.Join(ffDir, "ffprobe") {
		t.Fatalf("FindFFprobeBinary 应优先命中内置目录，got=%q", got)
	}
}
