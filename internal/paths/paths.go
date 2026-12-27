package paths

import (
	"os"
	"path/filepath"
)

const appDirName = "AniKino"

// AppPaths 统一管理各操作系统标准路径下的配置、数据库、缓存、日志与运行时目录。
type AppPaths struct {
	ConfigDir  string // 配置与 SQLite 主目录
	DBFile     string // SQLite 数据库文件路径
	CacheDir   string // 图片与缩略图缓存目录
	LogDir     string // 运行日志目录
	RuntimeDir string // 自动下载的 libmpv 与着色器存放目录
	ShaderDir  string // GLSL 超分与画质增强着色器目录
	FontDir    string // 字幕兜底字体目录
	PluginsDir string // 已安装插件存放目录
}

// Resolve 解析并创建应用所需的全部标准目录。
func Resolve() (*AppPaths, error) {
	cfgBase, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	cacheBase, err := os.UserCacheDir()
	if err != nil {
		cacheBase = filepath.Join(cfgBase, "cache")
	}

	cfgDir := filepath.Join(cfgBase, appDirName)
	cacheDir := filepath.Join(cacheBase, appDirName)
	p := &AppPaths{
		ConfigDir:  cfgDir,
		DBFile:     filepath.Join(cfgDir, "anikino.db"),
		CacheDir:   filepath.Join(cacheDir, "images"),
		LogDir:     filepath.Join(cfgDir, "logs"),
		RuntimeDir: filepath.Join(cfgDir, "runtime"),
		ShaderDir:  filepath.Join(cfgDir, "runtime", "shaders"),
		FontDir:    filepath.Join(cfgDir, "runtime", "fonts"),
		PluginsDir: filepath.Join(cfgDir, "plugins"),
	}

	for _, dir := range []string{p.ConfigDir, p.CacheDir, p.LogDir, p.RuntimeDir, p.ShaderDir, p.FontDir, p.PluginsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	return p, nil
}
