package plugin

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func writeTestAKPKG(t *testing.T, dir, name, manifestJSON string) string {
	t.Helper()
	pkgPath := filepath.Join(dir, name)
	f, err := os.Create(pkgPath)
	if err != nil {
		t.Fatalf("创建测试包失败: %v", err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("plugin.json")
	if err != nil {
		t.Fatalf("写入 plugin.json 失败: %v", err)
	}
	if _, err := w.Write([]byte(manifestJSON)); err != nil {
		t.Fatalf("写入清单内容失败: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭 zip 失败: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("关闭文件失败: %v", err)
	}
	return pkgPath
}

func TestInspectPackageFile(t *testing.T) {
	tmp := t.TempDir()
	mgr := NewManager(tmp, "1.0.7", nil, nil)

	pkgPath := writeTestAKPKG(t, tmp, "demo-theme.akpkg", `{
		"id": "ani-kino-theme-demo",
		"name": "测试主题",
		"version": "1.2.0",
		"minVersion": "1.0.0",
		"author": "wushuo",
		"description": "用于验证本地插件预检信息",
		"type": "theme",
		"style": "theme.css"
	}`)

	// 未安装且版本兼容
	preview, err := mgr.InspectPackageFile(pkgPath)
	if err != nil {
		t.Fatalf("InspectPackageFile 失败: %v", err)
	}
	if preview.Manifest.Name != "测试主题" || preview.Manifest.Version != "1.2.0" || preview.Manifest.Author != "wushuo" {
		t.Fatalf("清单解析不符: %+v", preview.Manifest)
	}
	if !preview.Compatible || preview.Installed || preview.FileName != "demo-theme.akpkg" || preview.FileSize <= 0 {
		t.Fatalf("预检状态异常: %+v", preview)
	}

	// 模拟已安装旧版本，应提示覆盖更新
	mgr.mu.Lock()
	mgr.plugins["ani-kino-theme-demo"] = &loadedPlugin{
		info: model.InstalledPlugin{
			Manifest: model.PluginManifest{ID: "ani-kino-theme-demo", Version: "1.0.0"},
		},
	}
	mgr.mu.Unlock()

	preview2, err := mgr.InspectPackageFile(pkgPath)
	if err != nil {
		t.Fatalf("第二次 InspectPackageFile 失败: %v", err)
	}
	if !preview2.Installed || preview2.InstalledVersion != "1.0.0" {
		t.Fatalf("未正确识别已安装旧版本: %+v", preview2)
	}

	// 高于当前 App 版本的插件应标记不兼容
	incompatPath := writeTestAKPKG(t, tmp, "future.akpkg", `{
		"id": "ani-kino-theme-future",
		"name": "未来主题",
		"version": "2.0.0",
		"minVersion": "9.9.0",
		"type": "theme",
		"style": "theme.css"
	}`)
	preview3, err := mgr.InspectPackageFile(incompatPath)
	if err != nil {
		t.Fatalf("不兼容包预检不应返回解析错误: %v", err)
	}
	if preview3.Compatible || preview3.IncompatibleReason == "" {
		t.Fatalf("期望标记为不兼容并附原因，实际: %+v", preview3)
	}
}
