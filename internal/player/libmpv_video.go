package player

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/wushuo894/ani-kino/internal/model"
)

// ApplyVideoOptionsLive 播放中实时热切换独立画质、色彩、比例与解码开关。
func normalizeVideoRotate(deg int) int {
	d := ((deg % 360) + 360) % 360
	switch {
	case d >= 45 && d < 135:
		return 90
	case d >= 135 && d < 225:
		return 180
	case d >= 225 && d < 315:
		return 270
	default:
		return 0
	}
}

// ApplyVideoOptionsLive 返回真正应用选项的内核，供防抖保存时区分专属设置。
func (m *Manager) ApplyVideoOptionsLive(opts model.VideoQualityOptions) (string, error) {
	opts.HwdecMode = normalizeHwdecMode(opts.HwdecMode)
	opts.AspectMode = normalizeAspectMode(opts.AspectMode)
	opts.VideoRotate = normalizeVideoRotate(opts.VideoRotate)
	// 播放器会话统一使用 HDR 模式，旧开关仅在持久化设置中读取。
	opts.HDRMode = model.NormalizeHDRMode(opts.HDRMode)
	opts.HDRTargetPeak = model.NormalizeHDRTargetPeak(opts.HDRTargetPeak)
	opts.VideoBrightness = clampInt(opts.VideoBrightness, -50, 50)
	opts.VideoContrast = clampInt(opts.VideoContrast, -50, 50)
	opts.VideoSaturation = clampInt(opts.VideoSaturation, -50, 50)
	opts.VideoGamma = clampInt(opts.VideoGamma, -50, 50)

	m.mu.Lock()
	prevMirror := m.currentVideoOpts.VideoMirror
	m.cachedMediaInfoAt = time.Time{}
	surface := m.activeSurface
	native := m.activeNative
	m.mu.Unlock()

	if native != nil {
		if err := native.driver.setAspectMode(opts.AspectMode); err != nil {
			return "", err
		}
		if err := native.driver.setVideoTransform(opts.VideoRotate, opts.VideoMirror); err != nil {
			return "", err
		}
		if err := native.driver.setVideoEnhancements(
			opts.AVMetalFXUpscale,
			opts.VideoBrightness,
			opts.VideoContrast,
			opts.VideoSaturation,
			opts.VideoGamma,
		); err != nil {
			return "", err
		}
		m.mu.Lock()
		m.currentVideoOpts = opts
		m.mu.Unlock()
		return model.PlaybackEngineAVPlayer, nil
	}

	m.selectAnime4KShaders(ResolveAnime4KShaders(m.shaderDir, opts.Anime4KMode))

	applyVideoProperties(opts, runtime.GOOS == "windows", hdrOutputConfigured(surface), func(name, value string) {
		_ = m.SetProperty(name, value)
	})
	if opts.VideoMirror != prevMirror {
		if opts.VideoMirror {
			_ = m.Command("vf add @anikino_mirror:hflip")
		} else {
			_ = m.Command("vf remove @anikino_mirror")
		}
	}
	_ = m.SetProperty("hwdec", resolveEffectiveHwdec(opts.HwdecMode))

	m.mu.Lock()
	m.currentVideoOpts = opts
	m.mu.Unlock()
	return model.PlaybackEngineMPV, nil
}

// applyVideoProperties 将画质选项转换为当前渲染器支持的 mpv 属性。
func applyVideoProperties(opts model.VideoQualityOptions, gpuNext, edr bool, set func(name, value string)) {
	hdrMode := model.NormalizeHDRMode(opts.HDRMode)
	// gpu-next 可自动协商显示器的 HDR 格式；另外两档统一向 SDR 目标输出。
	if gpuNext {
		if hdrMode == model.HDRModeAuto {
			set("target-colorspace-hint", "auto")
		} else {
			set("target-colorspace-hint", "no")
		}
	}
	switch {
	case hdrMode == model.HDRModeToneMap && gpuNext:
		set("hdr-compute-peak", "yes")
		set("tone-mapping", "spline")
		set("tone-mapping-mode", "hybrid")
	case hdrMode == model.HDRModeToneMap:
		set("hdr-compute-peak", "no")
		set("tone-mapping", "bt.2390")
	default:
		set("hdr-compute-peak", "no")
		set("tone-mapping", "auto")
	}
	if peak := model.NormalizeHDRTargetPeak(opts.HDRTargetPeak); peak > 0 && hdrMode != model.HDRModeOff {
		set("target-peak", strconv.Itoa(peak))
	} else {
		set("target-peak", "auto")
	}
	if opts.Deband {
		set("deband", "yes")
	} else {
		set("deband", "no")
	}
	if opts.HighQualityScale {
		set("scale", "ewa_lanczossharp")
		set("cscale", "ewa_lanczos")
		set("dscale", "mitchell")
	} else {
		set("scale", "bilinear")
		set("cscale", "bilinear")
		set("dscale", "bilinear")
	}
	if opts.Interpolation {
		set("video-sync", "display-resample")
		set("interpolation", "yes")
		set("tscale", "oversample")
	} else {
		set("interpolation", "no")
	}
	if opts.ICCProfileAuto && !edr {
		set("icc-profile-auto", "yes")
	} else {
		set("icc-profile-auto", "no")
	}
	switch normalizeAspectMode(opts.AspectMode) {
	case "fill":
		set("keepaspect", "yes")
		set("panscan", "1.0")
	case "stretch":
		set("keepaspect", "no")
		set("panscan", "0.0")
	default:
		set("keepaspect", "yes")
		set("panscan", "0.0")
	}
	set("video-rotate", strconv.Itoa(normalizeVideoRotate(opts.VideoRotate)))
	set("brightness", strconv.Itoa(opts.VideoBrightness))
	set("contrast", strconv.Itoa(opts.VideoContrast))
	set("saturation", strconv.Itoa(opts.VideoSaturation))
	set("gamma", strconv.Itoa(opts.VideoGamma))
}

func normalizeHwdecMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "auto-safe", "auto-copy", "no":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "auto-safe"
	}
}

// resolveEffectiveHwdec 返回传递给 libmpv 的实际 hwdec 参数：
// Linux vo=libmpv（GtkGLArea OpenGL）模式下，NVIDIA 驱动使用 cuda 零拷贝互操作容易出现前后帧乱序跳动，
// 因此将默认的 auto-safe 自动映射为 auto-copy（依然走 GPU 硬解，规避 CUDA-GL 互操作抖动）。
func resolveEffectiveHwdec(mode string) string {
	norm := normalizeHwdecMode(mode)
	if runtime.GOOS == "linux" && norm == "auto-safe" {
		return "auto-copy"
	}
	return norm
}

func normalizeAspectMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "fill", "stretch":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "auto"
	}
}

func normalizeASSOverride(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "yes", "force":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "no"
	}
}

func normalizeScreenshotFormat(fmtName string) string {
	switch strings.ToLower(strings.TrimSpace(fmtName)) {
	case "webp", "jpg", "jpeg":
		if strings.ToLower(strings.TrimSpace(fmtName)) == "jpeg" {
			return "jpg"
		}
		return strings.ToLower(strings.TrimSpace(fmtName))
	default:
		return "png"
	}
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func clampFloat(v, minV, maxV, def float64) float64 {
	if v <= 0 {
		return def
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// ensureLoaded 仅在动态库的必需导出全部绑定成功后发布 API。
func (m *Manager) ensureLoaded(customPath string) (*libmpvAPI, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	libPath := m.discoverLibmpv(customPath)
	if libPath == "" {
		return nil, errors.New("尚未下载 libmpv 内核：请前往「设置 → 内核与画质」点击「一键下载内核与资源」")
	}
	if m.api != nil && m.api.libPath == libPath {
		return m.api, nil
	}

	api, err := loadLibmpv(libPath)
	if err != nil {
		return nil, err
	}
	m.api = api
	return api, nil
}

// ValidateLibmpvPath 校验新填写的自定义内核。留空时由播放器自动查找内置或系统内核。
func ValidateLibmpvPath(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	if info, err := os.Stat(path); err != nil {
		return fmt.Errorf("无法读取自定义 libmpv 动态库（%s）：%w", path, err)
	} else if info.IsDir() {
		return fmt.Errorf("请选择 libmpv 动态库文件（%s）", path)
	}
	api, err := loadLibmpv(path)
	if err != nil {
		return err
	}
	closeSharedLib(api.handle)
	return nil
}

// loadLibmpv 使用同一套绑定逻辑验证设置和加载播放内核。
func loadLibmpv(path string) (*libmpvAPI, error) {
	h, err := openSharedLib(path)
	if err != nil {
		return nil, fmt.Errorf("加载 libmpv 动态库失败（%s）：%w", path, err)
	}
	api := &libmpvAPI{handle: h, libPath: path}
	err = bindLibmpvSymbols(h,
		libmpvSymbol{"mpv_client_api_version", &api.clientAPIVersion},
		libmpvSymbol{"mpv_create", &api.create},
		libmpvSymbol{"mpv_initialize", &api.initialize},
		libmpvSymbol{"mpv_set_option_string", &api.setOptionString},
		libmpvSymbol{"mpv_set_property_string", &api.setPropertyString},
		libmpvSymbol{"mpv_command_string", &api.commandString},
		libmpvSymbol{"mpv_get_property_string", &api.getPropertyString},
		libmpvSymbol{"mpv_free", &api.free},
		libmpvSymbol{"mpv_wait_event", &api.waitEvent},
		libmpvSymbol{"mpv_request_log_messages", &api.requestLogMessages},
		libmpvSymbol{"mpv_terminate_destroy", &api.terminateDestroy},
	)
	if err != nil {
		closeSharedLib(h)
		return nil, fmt.Errorf("无效的 libmpv 动态库（%s）：%w", path, err)
	}
	return api, nil
}

// verifySharedLibSymbol 为下载流程临时加载动态库，验证指定符号并释放库引用。
func verifySharedLibSymbol(path, symbol string) error {
	handle, err := openSharedLib(path)
	if err != nil {
		return err
	}
	defer closeSharedLib(handle)
	_, err = sharedLibSymbol(handle, symbol)
	return err
}

type libmpvSymbol struct {
	name string
	fn   any
}

// bindLibmpvSymbols 显式检查导出，缺少符号时返回普通错误。
func bindLibmpvSymbols(handle uintptr, symbols ...libmpvSymbol) error {
	for _, symbol := range symbols {
		addr, err := sharedLibSymbol(handle, symbol.name)
		if err != nil {
			return fmt.Errorf("缺少必需符号 %s：%w", symbol.name, err)
		}
		purego.RegisterFunc(symbol.fn, addr)
	}
	return nil
}

func (m *Manager) discoverLibmpv(customPath string) string {
	candidates := make([]string, 0, 6)
	if strings.TrimSpace(customPath) != "" {
		candidates = append(candidates, strings.TrimSpace(customPath))
	}

	// 仅扫描应用自身 runtime/libmpv 目录中的同进程动态库
	libDir := filepath.Join(m.runtimeDir, "libmpv")
	switch runtime.GOOS {
	case "darwin":
		candidates = append(candidates,
			filepath.Join(libDir, "libmpv.dylib"),
			filepath.Join(libDir, "libmpv.2.dylib"),
			filepath.Join(m.runtimeDir, "libmpv.dylib"),
			filepath.Join(m.runtimeDir, "libmpv.2.dylib"),
		)
	case "windows":
		candidates = append(candidates,
			filepath.Join(libDir, "libmpv-2.dll"),
			filepath.Join(libDir, "mpv-2.dll"),
			filepath.Join(m.runtimeDir, "libmpv-2.dll"),
		)
	default:
		candidates = append(candidates,
			filepath.Join(libDir, "libmpv.so.2"),
			filepath.Join(libDir, "libmpv.so.1"),
			filepath.Join(libDir, "libmpv.so"),
			// Linux 各发行版 ABI 差异大，优先复用系统包管理器安装的 libmpv2 / libmpv1
			"/usr/lib/x86_64-linux-gnu/libmpv.so.2",
			"/usr/lib/aarch64-linux-gnu/libmpv.so.2",
			"/usr/lib64/libmpv.so.2",
			"/usr/lib/libmpv.so.2",
			"/usr/local/lib/libmpv.so.2",
			"/usr/lib/x86_64-linux-gnu/libmpv.so.1",
			"/usr/lib/aarch64-linux-gnu/libmpv.so.1",
			"/usr/lib64/libmpv.so.1",
			"/usr/lib/libmpv.so.1",
			"/usr/lib/x86_64-linux-gnu/libmpv.so",
			"/usr/lib/aarch64-linux-gnu/libmpv.so",
			"/usr/lib64/libmpv.so",
			"/usr/lib/libmpv.so",
		)
	}

	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	if runtime.GOOS == "linux" {
		if found := discoverLinuxLibmpvViaLdconfig(); found != "" {
			return found
		}
	}
	return ""
}

// discoverLinuxLibmpvViaLdconfig 通过 ldconfig -p 扫描系统动态库缓存，兼容非标准 multiarch 或自定义前缀路径。
func discoverLinuxLibmpvViaLdconfig() string {
	out, err := exec.Command("ldconfig", "-p").Output()
	if err != nil {
		return ""
	}
	var fallback string
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, "libmpv.so") {
			continue
		}
		idx := strings.Index(line, "=>")
		if idx < 0 {
			continue
		}
		p := strings.TrimSpace(line[idx+2:])
		if p == "" {
			continue
		}
		info, statErr := os.Stat(p)
		if statErr != nil || info.IsDir() {
			continue
		}
		if strings.Contains(filepath.Base(p), "libmpv.so.2") {
			return p
		}
		if fallback == "" {
			fallback = p
		}
	}
	return fallback
}

func detectChapterSkipKind(title string) string {
	low := strings.ToLower(strings.TrimSpace(title))
	if low == "" {
		return ""
	}
	for _, kw := range []string{"opening", "intro", "片头"} {
		if strings.Contains(low, kw) {
			return "op"
		}
	}
	if low == "op" || (strings.HasPrefix(low, "op") && len(low) <= 4) {
		return "op"
	}
	for _, kw := range []string{"ending", "outro", "片尾"} {
		if strings.Contains(low, kw) {
			return "ed"
		}
	}
	if low == "ed" || (strings.HasPrefix(low, "ed") && len(low) <= 4) {
		return "ed"
	}
	return ""
}

// decodedComponentDepth 只从已知像素格式读取分量位深。videotoolbox 等硬件表面名称本身不包含位深。
func decodedComponentDepth(format string) string {
	pf := strings.ToLower(strings.TrimSpace(format))
	pf = strings.TrimSuffix(strings.TrimSuffix(pf, "le"), "be")
	switch pf {
	case "p010", "p210", "p410":
		return "10-bit"
	case "p012", "p212", "p412":
		return "12-bit"
	case "p016", "p216", "p416":
		return "16-bit"
	case "nv12", "nv21", "nv16", "nv24", "nv42", "yuyv422", "uyvy422",
		"rgb24", "bgr24", "rgba", "bgra", "argb", "abgr", "rgb0", "bgr0", "0rgb", "0bgr", "gray", "gray8":
		return "8-bit"
	}

	switch {
	case strings.HasPrefix(pf, "yuv"), strings.HasPrefix(pf, "gbr"):
		if strings.HasSuffix(pf, "p") {
			return "8-bit"
		}
		for _, bits := range []string{"9", "10", "12", "14", "16"} {
			if strings.HasSuffix(pf, "p"+bits) {
				return bits + "-bit"
			}
		}
	}
	return ""
}

// formatColorInfo 显示解码帧参数。PQ 是传输曲线，不能据此判定 HDR10 或杜比视界。
func formatColorInfo(pixfmt, hwPixfmt, primaries, gamma string) string {
	var parts []string
	depth := decodedComponentDepth(hwPixfmt)
	if depth == "" {
		depth = decodedComponentDepth(pixfmt)
	}
	if depth != "" {
		parts = append(parts, depth)
	}

	if label := colorPrimariesLabel(primaries); label != "" {
		parts = append(parts, label)
	}
	switch videoTransfer(gamma) {
	case "hdr-pq":
		parts = append(parts, "PQ (HDR)")
	case "hdr-hlg":
		parts = append(parts, "HLG (HDR)")
	case "sdr":
		parts = append(parts, "SDR")
	}
	return strings.Join(parts, " · ")
}

// colorPrimariesLabel 统一解码帧与渲染目标的色域名称，忽略内核返回的占位值。
func colorPrimariesLabel(primaries string) string {
	pr := strings.ToLower(strings.TrimSpace(primaries))
	switch {
	case strings.Contains(pr, "2020"):
		return "BT.2020"
	case pr == "display-p3" || pr == "p3-d65":
		return "Display P3"
	case strings.Contains(pr, "p3") || strings.Contains(pr, "dci"):
		return "DCI-P3"
	case strings.Contains(pr, "709"):
		return "BT.709"
	case pr == "" || pr == "unknown" || pr == "auto" || pr == "unspecified" || pr == "(null)" || pr == "null":
		return ""
	default:
		return strings.ToUpper(pr)
	}
}

// videoTransfer 仅按传输曲线识别动态范围，宽色域和线性空间本身不能证明显示器正在输出 HDR。
func videoTransfer(gamma string) string {
	gm := strings.ToLower(strings.TrimSpace(gamma))
	// 保留不同内核对 SMPTE ST 2084 的拼写兼容。
	if gm == "pq" || strings.Contains(gm, "2084") {
		return "hdr-pq"
	}
	switch gm {
	case "hlg", "arib-std-b67":
		return "hdr-hlg"
	case "srgb", "bt.1886", "bt.709", "gamma1.8", "gamma2.0", "gamma2.2", "gamma2.4", "gamma2.6", "gamma2.8", "prophoto":
		return "sdr"
	case "linear", "scrgb":
		return gm
	case "", "(null)", "null":
		return ""
	default:
		return "unknown"
	}
}

// readMPVRenderTarget 只读视频输出驱动的目标值。旧版内核或驱动缺少属性时不使用解码或滤镜参数补全。
func readMPVRenderTarget(api *libmpvAPI, ctx uintptr) (output, primaries string) {
	output = videoTransfer(readStringProp(api, ctx, "video-target-params/gamma"))
	primaries = colorPrimariesLabel(readStringProp(api, ctx, "video-target-params/primaries"))
	return output, primaries
}

// formatAudioInfo 将音频编码、声道数与采样率整理为紧凑标签（如 FLAC · 5.1 · 48 kHz）。
func formatAudioInfo(codec string, channels, sampleRate int) string {
	var parts []string
	if c := strings.ToUpper(strings.TrimSpace(codec)); c != "" {
		parts = append(parts, c)
	}
	switch channels {
	case 1:
		parts = append(parts, "1.0")
	case 2:
		parts = append(parts, "2.0")
	case 6:
		parts = append(parts, "5.1")
	case 8:
		parts = append(parts, "7.1")
	default:
		if channels > 0 {
			parts = append(parts, fmt.Sprintf("%dch", channels))
		}
	}
	if sampleRate > 0 {
		khz := float64(sampleRate) / 1000.0
		if sampleRate%1000 == 0 {
			parts = append(parts, fmt.Sprintf("%.0f kHz", khz))
		} else {
			parts = append(parts, fmt.Sprintf("%.1f kHz", khz))
		}
	}
	return strings.Join(parts, " · ")
}

func readStringProp(api *libmpvAPI, ctx uintptr, name string) string {
	ptr := api.getPropertyString(ctx, name)
	if ptr == nil {
		return ""
	}
	defer api.free(ptr)
	return goStringFromPtr(ptr)
}

func readFloatProp(api *libmpvAPI, ctx uintptr, name string) float64 {
	str := readStringProp(api, ctx, name)
	if str == "" {
		return 0
	}
	v, _ := strconv.ParseFloat(strings.TrimSpace(str), 64)
	return v
}

// goStringFromPtr 在原生字符串释放前复制内容，用指针偏移保留地址类型。
func goStringFromPtr(ptr *byte) string {
	if ptr == nil {
		return ""
	}
	var bytes []byte
	for i := uintptr(0); ; i++ {
		b := *(*byte)(unsafe.Add(unsafe.Pointer(ptr), i))
		if b == 0 {
			break
		}
		bytes = append(bytes, b)
	}
	return string(bytes)
}
