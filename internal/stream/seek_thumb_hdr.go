package stream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const (
	// SeekThumbHDRPQ 表示具有标准 BT.2020/PQ 基础层的片源。
	SeekThumbHDRPQ = "pq"
	// SeekThumbHDRHLG 表示采用 HLG（ARIB STD-B67）传输曲线的 HDR 片源。
	SeekThumbHDRHLG = "hlg"
	// SeekThumbDolbyVision 表示必须应用 Dolby Vision 元数据的片源，例如 Profile 5。
	SeekThumbDolbyVision = "dovi"
	seekThumbSDR         = "sdr"
	seekThumbDolbyP7     = "dovi-p7"
)

var (
	ffmpegLibplaceboMu    sync.RWMutex
	ffmpegLibplaceboCache = map[string]bool{}
)

// normalizeSeekThumbHDR 规范化查询参数中的 HDR 色调映射模式。
func normalizeSeekThumbHDR(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SeekThumbHDRPQ:
		return SeekThumbHDRPQ
	case SeekThumbHDRHLG:
		return SeekThumbHDRHLG
	case SeekThumbDolbyVision:
		return SeekThumbDolbyVision
	default:
		return ""
	}
}

// hasFFmpegLibplacebo 检测指定 ffmpeg 可执行文件是否编译了 libplacebo 滤镜并缓存结果。
func hasFFmpegLibplacebo(ffmpegBin string) bool {
	ffmpegLibplaceboMu.RLock()
	if cached, ok := ffmpegLibplaceboCache[ffmpegBin]; ok {
		ffmpegLibplaceboMu.RUnlock()
		return cached
	}
	ffmpegLibplaceboMu.RUnlock()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpegBin, "-hide_banner", "-filters")
	hideCommandWindow(cmd)
	out, err := cmd.Output()
	supported := err == nil && strings.Contains(string(out), " libplacebo ")

	ffmpegLibplaceboMu.Lock()
	ffmpegLibplaceboCache[ffmpegBin] = supported
	ffmpegLibplaceboMu.Unlock()
	return supported
}

type seekThumbFrame struct {
	target string
	sec    float64
	concat bool
}

// input 限定预览帧来源和时间点，远程文件继续使用媒体请求标识。
func (frame seekThumbFrame) input() []string {
	var args []string
	if strings.HasPrefix(frame.target, "http://") || strings.HasPrefix(frame.target, "https://") {
		args = append(args, "-user_agent", model.UserAgent())
	}
	if frame.concat {
		args = append(args, "-protocol_whitelist", "http,tcp", "-f", "concat", "-safe", "0")
	}
	return append(args, "-ss", strconv.FormatFloat(frame.sec, 'f', 6, 64), "-i", frame.target)
}

// seekThumbProbePath 优先复用同一套 FFmpeg 工具，避免探测器识别能力与解码器相差过大。
func seekThumbProbePath(ffmpegBin string) string {
	name := "ffprobe"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if filepath.IsAbs(ffmpegBin) {
		probe := filepath.Join(filepath.Dir(ffmpegBin), name)
		if _, err := exec.LookPath(probe); err == nil {
			return probe
		}
	}
	probe, _ := exec.LookPath(name)
	return probe
}

type seekThumbVideoMetadata struct {
	Codec    string `json:"codec_name"`
	Tag      string `json:"codec_tag_string"`
	Transfer string `json:"color_transfer"`
	Range    string `json:"color_range"`
	SideData []struct {
		Profile           int `json:"dv_profile"`
		BaseCompatibility int `json:"dv_bl_signal_compatibility_id"`
	} `json:"side_data_list"`
}

// seekThumbColorMode 将 P5 与可独立解码的 HDR10/HLG 基础层区分。缺少媒体标记时保留播放器提示。
func seekThumbColorMode(video seekThumbVideoMetadata, hint string) string {
	for _, data := range video.SideData {
		switch {
		case data.Profile == 5:
			return SeekThumbDolbyVision
		case data.Profile == 7:
			return seekThumbDolbyP7
		case data.Profile == 8 && data.BaseCompatibility == 1:
			return SeekThumbHDRPQ
		case data.Profile == 8 && data.BaseCompatibility == 4:
			return SeekThumbHDRHLG
		case data.Profile == 8 && data.BaseCompatibility == 2:
			return seekThumbSDR
		}
	}
	switch video.Transfer {
	case "smpte2084":
		return SeekThumbHDRPQ
	case "arib-std-b67":
		return SeekThumbHDRHLG
	case "bt709", "smpte170m", "smpte240m", "iec61966-2-1", "bt2020-10", "bt2020-12":
		return seekThumbSDR
	}
	switch video.Tag {
	case "dvh1", "dvhe":
		return SeekThumbDolbyVision
	}
	// 未标记的 HEVC 可能是 MPEG-TS 中的 P5，保留此类片源的保守提示。
	if hint != "" {
		return hint
	}
	return seekThumbSDR
}

// probeSeekThumbColor 检查实际视频轨道的色彩信息，忽略封面图与音轨。
func probeSeekThumbColor(ctx context.Context, ffmpegBin, target, hint string) (string, bool) {
	probe := seekThumbProbePath(ffmpegBin)
	if probe == "" {
		return hint, false
	}
	args := []string{"-v", "error", "-select_streams", "V:0", "-show_entries",
		"stream=codec_name,codec_tag_string,color_transfer,color_range:stream_side_data=dv_profile,dv_bl_signal_compatibility_id", "-of", "json"}
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		args = append(args, "-user_agent", model.UserAgent())
	}
	cmd := exec.CommandContext(ctx, probe, append(args, target)...)
	hideCommandWindow(cmd)
	out, err := cmd.Output()
	var response struct {
		Streams []seekThumbVideoMetadata `json:"streams"`
	}
	if err != nil || json.Unmarshal(out, &response) != nil || len(response.Streams) == 0 {
		return hint, false
	}
	video := response.Streams[0]
	mode := seekThumbColorMode(video, hint)
	if mode != SeekThumbDolbyVision && len(video.SideData) == 0 && video.Codec == "hevc" && video.Range == "pc" &&
		(video.Transfer == "" || video.Transfer == "unknown") && probeSeekThumbDolbyFrames(ctx, probe, target) {
		return SeekThumbDolbyVision, true
	}
	return mode, true
}

// probeSeekThumbDolbyFrames 识别 M2TS 中只存在于 RPU、缺少容器配置记录的 P5 信令。
func probeSeekThumbDolbyFrames(ctx context.Context, ffprobe, target string) bool {
	args := []string{"-v", "error", "-select_streams", "V:0", "-read_intervals", "%+#16", "-show_entries",
		"frame_side_data=side_data_type,vdr_rpu_profile,bl_video_full_range_flag,disable_residual_flag", "-of", "json"}
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		args = append(args, "-user_agent", model.UserAgent())
	}
	cmd := exec.CommandContext(ctx, ffprobe, append(args, target)...)
	hideCommandWindow(cmd)
	out, err := cmd.Output()
	var response struct {
		Frames []struct {
			SideData []struct {
				Type       string `json:"side_data_type"`
				Profile    *int   `json:"vdr_rpu_profile"`
				FullRange  int    `json:"bl_video_full_range_flag"`
				NoResidual int    `json:"disable_residual_flag"`
			} `json:"side_data_list"`
		} `json:"frames"`
	}
	if err != nil || json.Unmarshal(out, &response) != nil {
		return false
	}
	for _, frame := range response.Frames {
		for _, data := range frame.SideData {
			if data.Type == "Dolby Vision Metadata" && data.Profile != nil && *data.Profile == 0 && data.FullRange == 1 && data.NoResidual == 1 {
				return true
			}
		}
	}
	return false
}

// extractNativeSeekThumb 复用 AVFoundation 的解码和 SDR 色彩转换。
func extractNativeSeekThumb(ctx context.Context, ffmpegBin string, frame seekThumbFrame, mode, tmpPath string) error {
	if filepath.IsAbs(frame.target) {
		switch strings.ToLower(filepath.Ext(frame.target)) {
		case ".mp4", ".m4v", ".mov":
			if err := writeNativeSeekThumb(frame.target, frame.sec, tmpPath); err == nil {
				return nil
			}
		}
	}
	if mode == SeekThumbHDRPQ {
		return errors.New("AVFoundation 无法直接解码 HDR 缩略图")
	}

	return withSeekThumbHDRClip(ctx, ffmpegBin, frame, mode, tmpPath, func(clip seekThumbFrame) error {
		return writeNativeSeekThumb(clip.target, clip.sec, tmpPath)
	})
}

// withSeekThumbHDRClip 保存取帧所需的小段，并在回调返回后删除临时文件。
func withSeekThumbHDRClip(ctx context.Context, ffmpegBin string, frame seekThumbFrame, mode, tmpPath string, use func(seekThumbFrame) error) error {
	// 只转封装预览所需的小段视频，P5 必须保留 RPU，HLG 使用 AVPlayer 可解码的 HLG 基础层。
	clip, err := os.CreateTemp(filepath.Dir(tmpPath), ".seek-hdr-*.mp4")
	if err != nil {
		return err
	}
	clipPath := clip.Name()
	_ = clip.Close()
	defer os.Remove(clipPath)

	copyFrame, nativeSec, clipEnd := frame, 0.0, 1.5
	timestamps := "disabled"
	if frame.concat {
		// 蓝光清单已经包含目标前的预卷，保留关键帧并在原生生成器内定位。
		copyFrame.sec, nativeSec, clipEnd = 0, frame.sec, frame.sec+1.5
		timestamps = "make_zero"
	} else if mode == SeekThumbHDRHLG && filepath.IsAbs(frame.target) && frame.sec <= 15 {
		// 某些 hev1 片源只在首帧携带 HEVC 参数。开头的本地预览保留参数所在的短段。
		copyFrame.sec, nativeSec, clipEnd = 0, frame.sec, frame.sec+1.5
	}
	args := append([]string{"-hide_banner", "-loglevel", "error", "-y"}, copyFrame.input()...)
	args = append(args, "-map", "0:V:0", "-c:v", "copy")
	switch mode {
	case SeekThumbDolbyVision:
		args = append(args, "-tag:v", "dvh1", "-strict", "unofficial")
		if frame.concat {
			// 从蓝光 M2TS 码流内的 RPU 重建 MP4 所需的 Dolby Vision 配置盒。
			args = append(args, "-bsf:v", "dovi_rpu=compression=none")
		}
	case seekThumbDolbyP7:
		// 和 AVPlayer 一样抽取 P7 的 HDR10 基础层。
		args = append(args, "-tag:v", "hvc1", "-bsf:v", "hevc_mp4toannexb,dovi_split=mode=bl")
	case SeekThumbHDRHLG:
		args = append(args, "-tag:v", "hvc1", "-bsf:v", "filter_units=remove_types=62|63")
	}
	args = append(args, "-t", strconv.FormatFloat(clipEnd, 'f', 6, 64), "-avoid_negative_ts", timestamps, clipPath)
	cmd := exec.CommandContext(ctx, ffmpegBin, args...)
	hideCommandWindow(cmd)
	if err := cmd.Run(); err != nil {
		return err
	}
	return use(seekThumbFrame{target: clipPath, sec: nativeSec})
}

// extractSeekThumb 对原视频或蓝光播放时间轴的指定时间取帧，并输出 WebView 使用的 sRGB JPEG。
func extractSeekThumb(ctx context.Context, ffmpegBin string, frame seekThumbFrame, hdrMode, tmpPath string) error {
	hdr := hdrMode == SeekThumbHDRPQ || hdrMode == SeekThumbHDRHLG || hdrMode == SeekThumbDolbyVision || hdrMode == seekThumbDolbyP7
	if hdr && hdrMode != SeekThumbDolbyVision && runtime.GOOS == "darwin" {
		if err := extractNativeSeekThumb(ctx, ffmpegBin, frame, hdrMode, tmpPath); err == nil {
			return nil
		}
		_ = os.Remove(tmpPath)
	}

	if hdr && hasFFmpegLibplacebo(ffmpegBin) {
		// 输出 sRGB 像素，避免用 BT.709 传输曲线或 YUV 矩阵直接写 JPEG。
		filter := "libplacebo=w=240:h=2*trunc(ow*ih/iw/2):tonemapping=bt.2390:colorspace=gbr:color_primaries=bt709:color_trc=iec61966-2-1:format=rgb24"
		filter += ":apply_dolbyvision=" + strconv.FormatBool(hdrMode == SeekThumbDolbyVision)
		if hdrMode == SeekThumbDolbyVision {
			// P5 无标准 HDR 基础层。只有携带 RPU 的解码帧才可交给 libplacebo。
			filter = "sidedata=mode=select:type=DOVI_METADATA," + filter
		}
		if img, err := readSeekThumbRGB(ctx, ffmpegBin, frame, filter, "rgb24"); err == nil {
			return writeSeekThumbJPEG(tmpPath, img)
		}
	}
	if hdrMode == SeekThumbDolbyVision {
		return writeDolbySeekThumb(ctx, ffmpegBin, frame, tmpPath)
	}

	format := "rgb24"
	if hdr {
		format = "rgb48be"
	}
	img, err := readSeekThumbRGB(ctx, ffmpegBin, frame, "scale=240:-2", format)
	if err != nil {
		return err
	}
	if hdr {
		img = toneMapHDRImageToSDR(img, hdrMode)
	}
	return writeSeekThumbJPEG(tmpPath, img)
}

// readSeekThumbRGB 保留源矩阵和范围的解码结果，HDR 回退使用 16 位 RGB 避免提前量化。
func readSeekThumbRGB(ctx context.Context, ffmpegBin string, frame seekThumbFrame, filter, format string) (image.Image, error) {
	args := append([]string{"-hide_banner", "-loglevel", "error"}, frame.input()...)
	args = append(args, "-map", "0:V:0", "-frames:v", "1",
		"-vf", filter, "-pix_fmt", format, "-f", "image2pipe", "-vcodec", "png", "-")
	cmd := exec.CommandContext(ctx, ffmpegBin, args...)
	hideCommandWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, fmt.Errorf("缩略图没有可解码的帧：%w", err)
	}
	return img, nil
}

// writeSeekThumbJPEG 让编码器按 JPEG 的标准矩阵从 RGB 生成色度分量。
func writeSeekThumbJPEG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	encodeErr := jpeg.Encode(f, img, &jpeg.Options{Quality: 85})
	return errors.Join(encodeErr, f.Close())
}

// selectSeekThumb 先取时间桶起点。遇到黑帧时优先取桶末，避免选中刚开始淡入的画面。
func selectSeekThumb(take func(offset int) (bool, error)) error {
	for _, offset := range []int{0, seekThumbBucketSeconds - 1, seekThumbBucketSeconds / 2} {
		visible, err := take(offset)
		if err != nil {
			return err
		}
		if visible {
			return nil
		}
	}
	return errors.New("缩略图时间段没有可显示的画面")
}

// seekThumbHasPicture 验证 JPEG 可解码，并保留有实际内容的夜景和暗画面。
func seekThumbHasPicture(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		return false, err
	}
	bounds := img.Bounds()
	const nearBlack = 12 * 257
	minPixels := max(1, bounds.Dx()*bounds.Dy()/1000)
	visiblePixels := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if max(r, g, b) > nearBlack {
				visiblePixels++
				if visiblePixels >= minPixels {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// toneMapHDRImageToSDR 将 BT.2020 PQ / HLG 16-bit 帧映射为 BT.709 sRGB 图像。
func toneMapHDRImageToSDR(src image.Image, mode string) *image.RGBA {
	bounds := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	isHLG := mode == SeekThumbHDRHLG

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		dy := y - bounds.Min.Y
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r16, g16, b16, _ := src.At(x, y).RGBA()
			rf := float64(r16) / 65535.0
			gf := float64(g16) / 65535.0
			bf := float64(b16) / 65535.0

			var lr, lg, lb float64
			if isHLG {
				lr, lg, lb = hlgToLinear(rf, gf, bf)
			} else {
				lr = pqToLinear(rf)
				lg = pqToLinear(gf)
				lb = pqToLinear(bf)
			}

			dst.SetRGBA(x-bounds.Min.X, dy, seekThumbSDRPixel(lr, lg, lb))
		}
	}
	return dst
}

var seekThumbHableWhiteScale = 1 / hableCurve(10)

// seekThumbSDRPixel 将线性 BT.2020 颜色映射到 sRGB，供 PQ、HLG 和 P5 共用。
func seekThumbSDRPixel(r, g, b float64) color.RGBA {
	r709 := 1.660491*r - 0.587641*g - 0.072850*b
	g709 := -0.124550*r + 1.132900*g - 0.008349*b
	b709 := -0.018151*r - 0.100579*g + 1.118730*b
	if peak := max(r709, g709, b709); peak > 1e-6 {
		ratio := hableCurve(peak*2) * seekThumbHableWhiteScale / peak
		r709, g709, b709 = r709*ratio, g709*ratio, b709*ratio
	}
	r709, g709, b709 = fitSeekThumbSRGBGamut(r709, g709, b709)
	return color.RGBA{R: linearToSRGB8(r709), G: linearToSRGB8(g709), B: linearToSRGB8(b709), A: 255}
}

// fitSeekThumbSRGBGamut 向等亮度灰轴压缩超出 sRGB 的色度，保留通道差的比例。
func fitSeekThumbSRGBGamut(r, g, b float64) (float64, float64, float64) {
	low, high := min(r, g, b), max(r, g, b)
	if low >= 0 && high <= 1 {
		return r, g, b
	}
	y := min(1, max(0, 0.2126*r+0.7152*g+0.0722*b))
	chroma := 1.0
	if low < 0 {
		chroma = min(chroma, y/(y-low))
	}
	if high > 1 {
		chroma = min(chroma, (1-y)/(high-y))
	}
	return y + (r-y)*chroma, y + (g-y)*chroma, y + (b-y)*chroma
}

// pqToLinear 按 SMPTE ST 2084 逆 EOTF 将归一化 PQ 信号转为相对参考白（203 nit）的线性光强。
func pqToLinear(v float64) float64 {
	if v <= 0 {
		return 0
	}
	const (
		m1       = 2610.0 / 16384.0
		m2       = 2523.0 / 4096.0 * 128.0
		c1       = 3424.0 / 4096.0
		c2       = 2413.0 / 4096.0 * 32.0
		c3       = 2392.0 / 4096.0 * 32.0
		refWhite = 203.0
	)
	vp := math.Pow(v, 1.0/m2)
	num := math.Max(vp-c1, 0)
	den := c2 - c3*vp
	if den <= 1e-12 {
		return 10000.0 / refWhite
	}
	nits := 10000.0 * math.Pow(num/den, 1.0/m1)
	return nits / refWhite
}

// hlgToLinear 按 ITU-R BT.2100 HLG 逆 OETF + OOTF（γ=1.2）转为相对参考白的线性光强。
func hlgToLinear(r, g, b float64) (float64, float64, float64) {
	inv := func(v float64) float64 {
		const (
			a = 0.17883277
			b = 0.28466892
			c = 0.55991073
		)
		if v <= 0 {
			return 0
		}
		if v <= 0.5 {
			return (v * v) / 3.0
		}
		return (math.Exp((v-c)/a) + b) / 12.0
	}
	er, eg, eb := inv(r), inv(g), inv(b)
	ys := 0.2627*er + 0.6780*eg + 0.0593*eb
	gain := 0.0
	if ys > 0 {
		// 1000 nit 显示基准下 γ=1.2，缩放到 203 nit 参考白区间。
		gain = math.Pow(ys, 0.2) * (1000.0 / 203.0)
	}
	return er * gain, eg * gain, eb * gain
}

// hableCurve 是经典 Hable (Uncharted 2) 电影级色调映射曲线。
func hableCurve(x float64) float64 {
	const (
		a = 0.15
		b = 0.50
		c = 0.10
		d = 0.20
		e = 0.02
		f = 0.30
	)
	return ((x*(a*x+c*b) + d*e) / (x*(a*x+b) + d*f)) - e/f
}

// linearToSRGB8 将线性光强 [0, 1] 编码为 8-bit sRGB 像素值。
func linearToSRGB8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	var s float64
	if v <= 0.0031308 {
		s = 12.92 * v
	} else {
		s = 1.055*math.Pow(v, 1.0/2.4) - 0.055
	}
	n := int(math.Round(s * 255.0))
	if n < 0 {
		return 0
	}
	if n > 255 {
		return 255
	}
	return uint8(n)
}
