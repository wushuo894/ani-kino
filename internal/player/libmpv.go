package player

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/wushuo894/ani-kino/internal/model"
)

const (
	mpvEventNone     = 0
	mpvEventShutdown = 1
	mpvEventEndFile  = 7
)

type mpvEvent struct {
	EventID        int32
	Error          int32
	ReplyUserdata  uint64
	Data           uintptr
}

type libmpvAPI struct {
	handle             uintptr
	libPath            string
	clientAPIVersion   func() uint64
	create             func() uintptr
	initialize         func(ctx uintptr) int32
	setOptionString    func(ctx uintptr, name, data string) int32
	commandString      func(ctx uintptr, args string) int32
	getPropertyString  func(ctx uintptr, name string) uintptr
	free               func(data uintptr)
	waitEvent          func(ctx uintptr, timeout float64) *mpvEvent
	terminateDestroy   func(ctx uintptr)
}

// PlayRequest 描述一次独立原生窗口播放请求。
type PlayRequest struct {
	Title          string
	TargetURL      string // 本地文件路径或直链 URL
	Subtitles      []string
	DanmakuASSPath string // 转换后的 ASS 弹幕文件（可选）
	StartSec       float64
	PresetID       string
	Settings       model.AppSettings
	OnProgress     func(posSec, durSec float64)
	OnFinished     func(posSec, durSec float64, naturalEnd bool)
}

// Manager 封装 libmpv 动态库发现、加载、4 档超分应用与独立原生播放窗口控制。
type Manager struct {
	runtimeDir string
	shaderDir  string
	fontDir    string

	mu            sync.Mutex
	api           *libmpvAPI
	activeCtx     uintptr
	playing       bool
	currentTitle  string
	currentPreset string

	downloading   bool
	downloadStage string
	downloadPct   int
	downloadErr   string
	cancelDL      context.CancelFunc
}

// NewManager 创建播放器管理器。
func NewManager(runtimeDir, shaderDir, fontDir string) *Manager {
	return &Manager{
		runtimeDir:    runtimeDir,
		shaderDir:     shaderDir,
		fontDir:       fontDir,
		currentPreset: "anime4k",
	}
}

// Status 返回当前 libmpv 动态库、着色器与播放状态快照。
func (m *Manager) Status(customPath string) model.PlayerRuntimeStatus {
	m.mu.Lock()
	defer m.mu.Unlock()

	libPath := m.discoverLibmpv(customPath)
	version := ""
	ready := libPath != ""
	if ready && m.api != nil && m.api.libPath == libPath && m.api.clientAPIVersion != nil {
		v := m.api.clientAPIVersion()
		version = fmt.Sprintf("%d.%d", v>>16, v&0xffff)
	}
	shaderCount := CountInstalledShaders(m.shaderDir)

	return model.PlayerRuntimeStatus{
		LibmpvReady:      ready,
		LibmpvPath:       libPath,
		LibmpvVersion:    version,
		ShadersReady:     shaderCount > 0,
		ShaderCount:      shaderCount,
		FontReady:        HasFallbackFont(m.fontDir),
		Downloading:      m.downloading,
		DownloadStage:    m.downloadStage,
		DownloadProgress: m.downloadPct,
		DownloadError:    m.downloadErr,
		Playing:          m.playing,
		CurrentTitle:     m.currentTitle,
		CurrentPreset:    m.currentPreset,
	}
}

// DownloadAssets 触发异步下载 Anime4K 超分着色器包与思源黑体兜底字体。
func (m *Manager) DownloadAssets(proxyURL string) error {
	m.mu.Lock()
	if m.downloading {
		m.mu.Unlock()
		return errors.New("已有下载任务正在进行")
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.downloading = true
	m.downloadStage = "正在准备下载..."
	m.downloadPct = 0
	m.downloadErr = ""
	m.cancelDL = cancel
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			m.downloading = false
			m.cancelDL = nil
			m.mu.Unlock()
		}()
		_, err := DownloadShaders(ctx, m.shaderDir, proxyURL, func(stage string, pct int) {
			m.mu.Lock()
			m.downloadStage = stage
			m.downloadPct = pct * 80 / 100
			m.mu.Unlock()
		})
		if err == nil {
			_ = DownloadFallbackFont(ctx, m.fontDir, proxyURL, func(stage string, pct int) {
				m.mu.Lock()
				m.downloadStage = stage
				m.downloadPct = pct
				m.mu.Unlock()
			})
			m.mu.Lock()
			m.downloadStage = "着色器与兜底字体已就绪"
			m.downloadPct = 100
			m.mu.Unlock()
		}
		if err != nil {
			m.mu.Lock()
			m.downloadErr = err.Error()
			m.mu.Unlock()
		}
	}()
	return nil
}

// CancelDownload 取消正在进行的着色器/内核下载。
func (m *Manager) CancelDownload() {
	m.mu.Lock()
	cancel := m.cancelDL
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Play 启动独立原生 libmpv 窗口播放指定媒体。
func (m *Manager) Play(req PlayRequest) error {
	api, err := m.ensureLoaded(req.Settings.LibmpvPath)
	if err != nil {
		return err
	}

	// 若当前已有播放窗口，先平滑关闭
	m.Stop()

	ctx := api.create()
	if ctx == 0 {
		return errors.New("创建 libmpv 实例失败")
	}

	preset := ResolvePreset(req.PresetID)
	m.applyOptions(api, ctx, req, preset)

	if code := api.initialize(ctx); code < 0 {
		api.terminateDestroy(ctx)
		return fmt.Errorf("初始化 libmpv 失败（错误码 %d）", code)
	}

	// 挂载外挂字幕
	for _, sub := range req.Subtitles {
		if strings.TrimSpace(sub) != "" {
			_ = api.commandString(ctx, fmt.Sprintf("sub-add %s", quoteMPV(sub)))
		}
	}
	// 挂载动态 ASS 弹幕层（交由 libass 原生渲染，不影响主字幕轨）
	if strings.TrimSpace(req.DanmakuASSPath) != "" {
		_ = api.commandString(ctx, fmt.Sprintf("sub-add %s auto Danmaku", quoteMPV(req.DanmakuASSPath)))
	}

	// 加载目标媒体
	if code := api.commandString(ctx, fmt.Sprintf("loadfile %s replace", quoteMPV(req.TargetURL))); code < 0 {
		api.terminateDestroy(ctx)
		return fmt.Errorf("加载视频失败（错误码 %d）", code)
	}

	m.mu.Lock()
	m.activeCtx = ctx
	m.playing = true
	m.currentTitle = req.Title
	m.currentPreset = preset.ID
	m.mu.Unlock()

	// 在后台事件循环等待播放结束并记录进度
	go m.runEventLoop(api, ctx, req)
	return nil
}

// Stop 关闭当前正在运行的独立 libmpv 播放窗口。
func (m *Manager) Stop() {
	m.mu.Lock()
	api := m.api
	ctx := m.activeCtx
	m.mu.Unlock()
	if api != nil && ctx != 0 {
		_ = api.commandString(ctx, "quit")
	}
}

func (m *Manager) applyOptions(api *libmpvAPI, ctx uintptr, req PlayRequest, preset model.PlayerPreset) {
	setOpt := func(k, v string) {
		_ = api.setOptionString(ctx, k, v)
	}

	// 独立原生窗口 + 现代 GPU 渲染管线（支持 HDR / 杜比视界 / GLSL 超分）
	setOpt("force-window", "yes")
	setOpt("vo", "gpu-next")
	setOpt("hwdec", "auto-safe")
	setOpt("osc", "yes")
	setOpt("input-default-bindings", "yes")
	setOpt("input-vo-keyboard", "yes")
	setOpt("keep-open", "no")
	setOpt("title", "AniKino - "+req.Title)
	setOpt("user-agent", model.UserAgent())

	// HDR 与杜比视界核心色彩参数
	setOpt("target-colorspace-hint", "yes")
	setOpt("tone-mapping", "spline")
	setOpt("hdr-compute-peak", "yes")
	if preset.HDRMode == "hdr-vivid" {
		setOpt("tone-mapping-mode", "hybrid")
	}
	if preset.Deband {
		setOpt("deband", "yes")
	} else {
		setOpt("deband", "no")
	}

	// 挂载超分 GLSL 着色器
	shaders := ResolveShaderPaths(m.shaderDir, preset)
	if len(shaders) > 0 {
		sep := ":"
		if runtime.GOOS == "windows" {
			sep = ";"
		}
		setOpt("glsl-shaders", strings.Join(shaders, sep))
	}

	// 音频与缓冲标准配置
	if req.Settings.AudioNormalize {
		setOpt("audio-normalize-downmix", "yes")
	}
	if req.Settings.AudioPassthrough {
		setOpt("audio-spdif", "ac3,eac3,dts-hd,truehd")
	}
	maxVol := req.Settings.MaxVolume
	if maxVol < 100 {
		maxVol = 150
	}
	setOpt("volume-max", strconv.Itoa(maxVol))

	cacheMB := req.Settings.DemuxerCacheMB
	if cacheMB < 64 {
		cacheMB = 256
	}
	setOpt("cache", "yes")
	setOpt("demuxer-max-bytes", fmt.Sprintf("%dMiB", cacheMB))

	// 挂载内置 AniKino Lua 脚本（F1~F4 切预设、z/x 字幕偏移、章节跳过 OP/ED）
	if scriptPath, err := EnsureLuaScript(m.runtimeDir, m.shaderDir, req.Settings.SkipIntroEnabled); err == nil {
		setOpt("script", scriptPath)
	}
	// 挂载思源黑体兜底字体目录
	if HasFallbackFont(m.fontDir) {
		setOpt("sub-fonts-dir", m.fontDir)
		setOpt("sub-font", "Noto Sans CJK SC")
	}

	// 音轨与字幕语言偏好 + 续播位置
	if req.Settings.PreferAudioLang != "" {
		setOpt("alang", req.Settings.PreferAudioLang)
	}
	if req.Settings.PreferSubtitleLang != "" {
		setOpt("slang", req.Settings.PreferSubtitleLang)
	}
	setOpt("sub-auto", "fuzzy")
	if req.StartSec > 5 {
		setOpt("start", fmt.Sprintf("%.1f", req.StartSec))
	}
}

func (m *Manager) runEventLoop(api *libmpvAPI, ctx uintptr, req PlayRequest) {
	var lastPos, lastDur float64
	naturalEnd := false
	defer func() {
		api.terminateDestroy(ctx)
		m.mu.Lock()
		if m.activeCtx == ctx {
			m.activeCtx = 0
			m.playing = false
			m.currentTitle = ""
		}
		m.mu.Unlock()
		if req.OnFinished != nil {
			req.OnFinished(lastPos, lastDur, naturalEnd)
		}
	}()

	for {
		ev := api.waitEvent(ctx, 2.0)
		if ev == nil {
			continue
		}
		if pos := readFloatProp(api, ctx, "time-pos"); pos > 0 {
			lastPos = pos
		}
		if dur := readFloatProp(api, ctx, "duration"); dur > 0 {
			lastDur = dur
		}
		if req.OnProgress != nil && lastPos > 0 {
			req.OnProgress(lastPos, lastDur)
		}
		if ev.EventID == mpvEventEndFile {
			if lastDur > 0 && lastPos/lastDur >= 0.92 {
				naturalEnd = true
			}
			return
		}
		if ev.EventID == mpvEventShutdown {
			return
		}
	}
}

func (m *Manager) ensureLoaded(customPath string) (*libmpvAPI, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	libPath := m.discoverLibmpv(customPath)
	if libPath == "" {
		return nil, errors.New("未检测到 libmpv 动态库：请在设置页配置路径或安装 mpv（macOS 可执行 brew install mpv）")
	}
	if m.api != nil && m.api.libPath == libPath {
		return m.api, nil
	}

	h, err := openSharedLib(libPath)
	if err != nil {
		return nil, fmt.Errorf("加载 libmpv 动态库失败（%s）：%w", libPath, err)
	}
	api := &libmpvAPI{handle: h, libPath: libPath}
	purego.RegisterLibFunc(&api.clientAPIVersion, h, "mpv_client_api_version")
	purego.RegisterLibFunc(&api.create, h, "mpv_create")
	purego.RegisterLibFunc(&api.initialize, h, "mpv_initialize")
	purego.RegisterLibFunc(&api.setOptionString, h, "mpv_set_option_string")
	purego.RegisterLibFunc(&api.commandString, h, "mpv_command_string")
	purego.RegisterLibFunc(&api.getPropertyString, h, "mpv_get_property_string")
	purego.RegisterLibFunc(&api.free, h, "mpv_free")
	purego.RegisterLibFunc(&api.waitEvent, h, "mpv_wait_event")
	purego.RegisterLibFunc(&api.terminateDestroy, h, "mpv_terminate_destroy")
	m.api = api
	return api, nil
}

func (m *Manager) discoverLibmpv(customPath string) string {
	candidates := make([]string, 0, 10)
	if strings.TrimSpace(customPath) != "" {
		candidates = append(candidates, strings.TrimSpace(customPath))
	}

	switch runtime.GOOS {
	case "darwin":
		candidates = append(candidates,
			filepath.Join(m.runtimeDir, "libmpv.2.dylib"),
			filepath.Join(m.runtimeDir, "libmpv.dylib"),
			"/opt/homebrew/lib/libmpv.2.dylib",
			"/opt/homebrew/lib/libmpv.dylib",
			"/usr/local/lib/libmpv.2.dylib",
			"/usr/local/lib/libmpv.dylib",
			"/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib",
			"/Applications/IINA.app/Contents/Frameworks/libmpv.1.dylib",
		)
	case "windows":
		candidates = append(candidates,
			filepath.Join(m.runtimeDir, "libmpv-2.dll"),
			filepath.Join(m.runtimeDir, "mpv-2.dll"),
			filepath.Join(m.runtimeDir, "libmpv.dll"),
		)
	default:
		candidates = append(candidates,
			filepath.Join(m.runtimeDir, "libmpv.so.2"),
			filepath.Join(m.runtimeDir, "libmpv.so"),
			"/usr/lib/x86_64-linux-gnu/libmpv.so.2",
			"/usr/lib/libmpv.so.2",
			"/usr/lib/libmpv.so",
		)
	}

	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

func readFloatProp(api *libmpvAPI, ctx uintptr, name string) float64 {
	ptr := api.getPropertyString(ctx, name)
	if ptr == 0 {
		return 0
	}
	defer api.free(ptr)
	str := goStringFromPtr(ptr)
	v, _ := strconv.ParseFloat(strings.TrimSpace(str), 64)
	return v
}

func goStringFromPtr(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	var bytes []byte
	for i := uintptr(0); ; i++ {
		b := *(*byte)(unsafe.Pointer(ptr + i))
		if b == 0 {
			break
		}
		bytes = append(bytes, b)
	}
	return string(bytes)
}

func quoteMPV(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}
