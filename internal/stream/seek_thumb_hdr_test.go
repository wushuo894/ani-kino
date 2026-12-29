package stream

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestToneMapHDRImageToSDR(t *testing.T) {
	// 构造 3x1 的 16-bit 灰阶测试帧：暗部、中灰（PQ 0.508 ≈ 100 nit）、高光（PQ 0.752 ≈ 1000 nit）。
	src := image.NewRGBA64(image.Rect(0, 0, 3, 1))
	src.SetRGBA64(0, 0, color.RGBA64{R: 0, G: 0, B: 0, A: 65535})
	src.SetRGBA64(1, 0, color.RGBA64{R: 33300, G: 33300, B: 33300, A: 65535})
	src.SetRGBA64(2, 0, color.RGBA64{R: 49300, G: 49300, B: 49300, A: 65535})

	for _, mode := range []string{SeekThumbHDRPQ, SeekThumbHDRHLG} {
		dst := toneMapHDRImageToSDR(src, mode)
		c0 := dst.RGBAAt(0, 0)
		c1 := dst.RGBAAt(1, 0)
		c2 := dst.RGBAAt(2, 0)
		if c0.R != 0 || c0.G != 0 || c0.B != 0 {
			t.Fatalf("%s 模式纯黑像素映射异常: %+v", mode, c0)
		}
		if !(c0.R < c1.R && c1.R < c2.R) {
			t.Fatalf("%s 模式亮度未保持单调递增: dark=%d mid=%d high=%d", mode, c0.R, c1.R, c2.R)
		}
		if c1.R < 90 || c2.R < 180 {
			t.Fatalf("%s 模式映射结果过暗: mid=%d high=%d", mode, c1.R, c2.R)
		}
	}
}

// TestSeekThumbGamutCompression 确认宽色域高光在进入 sRGB 后保留亮度和色相。
func TestSeekThumbGamutCompression(t *testing.T) {
	const r, g, b = 0.6, -0.15, 1.2
	sr, sg, sb := fitSeekThumbSRGBGamut(r, g, b)
	if min(sr, sg, sb) < -1e-9 || max(sr, sg, sb) > 1+1e-9 {
		t.Fatalf("映射颜色超出 sRGB：%f %f %f", sr, sg, sb)
	}
	if math.Abs((r-g)/(b-g)-(sr-sg)/(sb-sg)) > 1e-9 {
		t.Fatalf("映射改变了色相：%f %f %f", sr, sg, sb)
	}
	if math.Abs(0.2126*(sr-r)+0.7152*(sg-g)+0.0722*(sb-b)) > 1e-9 {
		t.Fatalf("映射改变了亮度：%f %f %f", sr, sg, sb)
	}
}

// TestSeekThumbBluraySamples exercises the loopback thumbnail endpoint after a cut between ISO clips.
func TestSeekThumbBluraySamples(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("本机未安装 ffmpeg")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("无法解析用户主目录")
	}
	server, err := Start(nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client := &http.Client{Timeout: 10 * time.Second}
	for _, tc := range []struct{ file, hint string }{
		{"02_HDR10_HEVC_10bit_2clips_cut_12s.iso", SeekThumbHDRPQ},
		{"03_DV-P5_HEVC_10bit_2clips_cut_12s.iso", SeekThumbDolbyVision},
	} {
		t.Run(tc.file, func(t *testing.T) {
			if tc.hint == SeekThumbDolbyVision && seekThumbProbePath(ffmpeg) == "" {
				t.Skip("本机未安装 ffprobe")
			}
			sample := filepath.Join(home, "Downloads", "AniKino-HDR-Test", "MKV-ISO", tc.file)
			if _, err := os.Stat(sample); err != nil {
				t.Skip("本地 ISO 样片不存在")
			}
			response, err := client.Get(server.SeekThumbURL(server.BlurayISOURL(sample), 10, tc.hint))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("缩略图返回 HTTP %d", response.StatusCode)
			}
			frame, err := jpeg.Decode(response.Body)
			if err != nil || frame.Bounds().Dx() != 240 {
				t.Fatalf("无法读取 ISO 缩略图：%v", err)
			}
			if tc.hint == SeekThumbDolbyVision {
				assertSeekThumbDolbySampleColor(t, frame)
			}
		})
	}
}

// TestSeekThumbColorMode verifies that Dolby Vision profiles only use a compatible standard base layer.
func TestSeekThumbColorMode(t *testing.T) {
	for _, tc := range []struct {
		name, metadata, hint, want string
	}{
		{"P5", `{"color_transfer":"unknown","side_data_list":[{"dv_profile":5}]}`, SeekThumbHDRPQ, SeekThumbDolbyVision},
		{"P7", `{"side_data_list":[{"dv_profile":7}]}`, SeekThumbDolbyVision, seekThumbDolbyP7},
		{"P8.4", `{"side_data_list":[{"dv_profile":8,"dv_bl_signal_compatibility_id":4}]}`, SeekThumbHDRPQ, SeekThumbHDRHLG},
		{"SDR BT.2020", `{"color_transfer":"bt2020-10"}`, SeekThumbHDRPQ, seekThumbSDR},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var video seekThumbVideoMetadata
			if err := json.Unmarshal([]byte(tc.metadata), &video); err != nil {
				t.Fatal(err)
			}
			if got := seekThumbColorMode(video, tc.hint); got != tc.want {
				t.Fatalf("色彩模式 = %q，预期 %q", got, tc.want)
			}
		})
	}
}

// TestSeekThumbSkipsBlackBucketStart reproduces the HLG sample's black frame at the five-second bucket boundary.
func TestSeekThumbSkipsBlackBucketStart(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("本机未安装 ffmpeg")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("无法解析用户主目录")
	}
	path := filepath.Join(home, "Downloads", "AniKino-HDR-Test", "04_DV-P8.4-HLG_1080p_HEVC_10bit_24fps.mp4")
	if _, err := os.Stat(path); err != nil {
		t.Skip("本地 HLG 样片不存在")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	server := &Server{}
	dir := t.TempDir()
	first := filepath.Join(dir, "first.jpg")
	if err := extractSeekThumb(ctx, ffmpeg, seekThumbFrame{target: path, sec: 5}, SeekThumbHDRHLG, first); err != nil {
		t.Fatal(err)
	}
	if visible, err := seekThumbHasPicture(first); err != nil || visible {
		t.Fatalf("样片第 5 秒应为黑帧，检测结果 %t，错误 %v", visible, err)
	}
	result := filepath.Join(dir, "preview.jpg")
	if err := server.writeSeekThumb(ctx, ffmpeg, path, 5, SeekThumbHDRHLG, result); err != nil {
		t.Fatal(err)
	}
	if visible, err := seekThumbHasPicture(result); err != nil || !visible {
		t.Fatalf("时间桶应返回有效画面，检测结果 %t，错误 %v", visible, err)
	}
	f, err := os.Open(result)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	frame, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	peak := seekThumbPeak(frame)
	if peak <= 64*257 {
		t.Fatalf("时间桶应避开淡入暗场，RGB 峰值 = %d", peak/257)
	}
}

// seekThumbPeak measures whether the test fixture has reached its visible scene.
func seekThumbPeak(img image.Image) uint32 {
	bounds := img.Bounds()
	var peak uint32
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			peak = max(peak, r, g, b)
		}
	}
	return peak
}

// TestExtractHDRSeekThumbJPEGRealSample validates real SDR, HDR10 and Dolby Vision frames when samples are installed.
func TestExtractHDRSeekThumbJPEGRealSample(t *testing.T) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("本机未安装 ffmpeg")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("无法解析用户主目录")
	}
	for _, tc := range []struct{ file, mode string }{
		{"01_SDR_4K_2160p_AV1_8bit_50fps.mp4", seekThumbSDR},
		{"02_HDR10_1080p_HEVC_10bit_60fps.mp4", SeekThumbHDRPQ},
		{"03_DV-P5_1080p_HEVC_dvh1_10bit_60fps.mp4", SeekThumbDolbyVision},
		{"MKV-ISO/03_DV-P5_1080p_HEVC_dvh1_10bit_60fps_16s.mkv", SeekThumbDolbyVision},
		{"04_DV-P8.4-HLG_1080p_HEVC_10bit_24fps.mp4", SeekThumbHDRHLG},
		{"05_DV-P7.6-FEL_4K_2160p_HEVC_10bit_24fps.mp4", seekThumbDolbyP7},
	} {
		t.Run(tc.file, func(t *testing.T) {
			if tc.mode == SeekThumbDolbyVision && seekThumbProbePath(ffmpegBin) == "" {
				t.Skip("本机未安装 ffprobe")
			}
			sample := filepath.Join(home, "Downloads", "AniKino-HDR-Test", tc.file)
			if _, err := os.Stat(sample); err != nil {
				t.Skip("本地样片不存在")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if mode, ok := probeSeekThumbColor(ctx, ffmpegBin, sample, ""); !ok || mode != tc.mode {
				t.Fatalf("样片色彩模式 = %q，预期 %q", mode, tc.mode)
			}

			output := filepath.Join(t.TempDir(), "preview.jpg")
			// HLG 样片开头数秒本身为黑场，使用第十秒检查真正的可见画面。
			if err := extractSeekThumb(ctx, ffmpegBin, seekThumbFrame{target: sample, sec: 10}, tc.mode, output); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(output)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			img, err := jpeg.Decode(f)
			if err != nil || img.Bounds().Dx() != 240 {
				t.Fatalf("无法读取预览图：%v", err)
			}
			if peak := seekThumbPeak(img); peak < 0x3000 {
				t.Fatalf("样片缩略图异常偏暗，峰值 = %d", peak)
			}
			if tc.mode == SeekThumbDolbyVision {
				assertSeekThumbDolbySampleColor(t, img)
			}
			if tc.mode == SeekThumbHDRHLG && runtime.GOOS == "darwin" {
				// 样片第 10 秒中央是蓝色图案。旧抽帧结果跳到了后续淡色画面。
				var blueOverRed int64
				for y := 52; y < 82; y++ {
					for x := 106; x < 136; x++ {
						r, _, b, _ := img.At(x, y).RGBA()
						blueOverRed += int64(b) - int64(r)
					}
				}
				if got := blueOverRed / (30 * 30 * 257); got < 100 {
					t.Fatalf("HLG 预览中央偏离同帧蓝色图案，B-R 平均值 = %d", got)
				}
			}
		})
	}
}

// assertSeekThumbDolbySampleColor 检查 P5 样片的紫色图案，未应用 RPU 时该图案变为青绿色。
func assertSeekThumbDolbySampleColor(t *testing.T, img image.Image) {
	t.Helper()
	bounds := img.Bounds()
	purple := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r > g+18*257 && b > g+22*257 {
				purple++
			}
		}
	}
	if purple < bounds.Dx()*bounds.Dy()/10 {
		t.Fatalf("P5 缩略图应保留紫色图案，只找到 %d 个紫色像素", purple)
	}
}
