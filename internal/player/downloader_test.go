package player

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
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

	// 正常大小 .ttf 字体应导入成功并被 HasFallbackFont 识别
	goodFont := filepath.Join(tmp, "CustomCJK.ttf")
	if err := os.WriteFile(goodFont, bytes.Repeat([]byte{0x41}, 128*1024), 0o644); err != nil {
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

	// 包含 .otf 的 zip 也应能导入
	fontDir2 := filepath.Join(tmp, "fonts2")
	zipFont := filepath.Join(tmp, "noto.zip")
	if err := writeTestZip(zipFont, map[string][]byte{
		"sub/NotoSansCJKsc-Medium.otf": bytes.Repeat([]byte{0x42}, 150*1024),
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
