package stream

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"math"
	"os/exec"
	"strconv"
	"strings"
)

// seekThumbDolbyMetadata 对应 FFprobe 已解析的 RPU 字段，无需自行解析 Dolby Vision 位流。
type seekThumbDolbyMetadata struct {
	Type       string `json:"side_data_type"`
	Depth      int    `json:"bl_bit_depth"`
	Exponent   int    `json:"coef_log2_denom"`
	Nonlinear  string `json:"ycc_to_rgb_matrix"`
	Offset     string `json:"ycc_to_rgb_offset"`
	Linear     string `json:"rgb_to_lms_matrix"`
	Components []struct {
		Pivots string `json:"pivots"`
		Pieces []struct {
			Method      int    `json:"mapping_idc"`
			Poly        string `json:"poly_coef"`
			MMRConstant int64  `json:"mmr_constant"`
			MMR         string `json:"mmr_coef"`
		} `json:"pieces"`
	} `json:"components"`
}

type seekThumbDolbyPiece struct {
	coefficients []float64
	constant     float64
	mmr          bool
}

type seekThumbDolbyCurve struct {
	pivots []float64
	pieces []seekThumbDolbyPiece
}

// seekThumbDolbyNumbers 读取 FFprobe 输出的整数列表或有理数矩阵，并换算成浮点数。
func seekThumbDolbyNumbers(raw string, divisor float64) ([]float64, error) {
	var values []float64
	for _, field := range strings.Fields(raw) {
		num, den, fraction := strings.Cut(field, "/")
		value, err := strconv.ParseInt(num, 10, 64)
		if err != nil {
			return nil, err
		}
		scale := divisor
		if fraction {
			d, err := strconv.ParseInt(den, 10, 64)
			if err != nil || d == 0 {
				return nil, errors.New("无效的 Dolby Vision 矩阵分母")
			}
			scale *= float64(d)
		}
		values = append(values, float64(value)/scale)
	}
	return values, nil
}

// writeDolbySeekThumb 在 libplacebo 不可用时，用 FFmpeg 解码并按实际预览帧的 RPU 重建 P5 色彩。
func writeDolbySeekThumb(ctx context.Context, ffmpegBin string, source seekThumbFrame, output string) error {
	probe := seekThumbProbePath(ffmpegBin)
	if probe == "" {
		return errors.New("Dolby Vision 缩略图需要 FFprobe 读取 RPU")
	}
	return withSeekThumbHDRClip(ctx, ffmpegBin, source, SeekThumbDolbyVision, output, func(clip seekThumbFrame) error {
		return writeDolbySeekThumbClip(ctx, ffmpegBin, probe, clip, output)
	})
}

// writeDolbySeekThumbClip 用同一个短片和解码帧序号对齐 FFprobe 元数据与 FFmpeg 预览像素。
func writeDolbySeekThumbClip(ctx context.Context, ffmpegBin, probe string, clip seekThumbFrame, output string) error {
	entries := "frame=pts_time,width,height:frame_side_data=side_data_type,bl_bit_depth,coef_log2_denom," +
		"ycc_to_rgb_matrix,ycc_to_rgb_offset,rgb_to_lms_matrix:frame_side_data_component=pivots:" +
		"frame_side_data_piece=mapping_idc,poly_coef,mmr_constant,mmr_coef"
	// 限制探测窗口，避免解码目标帧后余下的内容。
	end := "%" + strconv.FormatFloat(clip.sec+0.25, 'f', 6, 64)
	cmd := exec.CommandContext(ctx, probe, "-v", "error", "-select_streams", "V:0",
		"-read_intervals", end, "-show_entries", entries, "-of", "json", clip.target)
	hideCommandWindow(cmd)
	data, err := cmd.Output()
	if err != nil {
		return err
	}
	var result struct {
		Frames []struct {
			PTS      string                   `json:"pts_time"`
			Width    int                      `json:"width"`
			Height   int                      `json:"height"`
			SideData []seekThumbDolbyMetadata `json:"side_data_list"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}

	for index, frame := range result.Frames {
		pts, err := strconv.ParseFloat(frame.PTS, 64)
		if err != nil || pts+0.000001 < clip.sec || frame.Width <= 0 || frame.Height <= 0 {
			continue
		}
		for _, metadata := range frame.SideData {
			if metadata.Type != "Dolby Vision Metadata" {
				continue
			}
			width := 240
			height := max(2, 2*int(math.Round(120*float64(frame.Height)/float64(frame.Width))))
			if height > 240 {
				height = 240
				width = max(2, 2*int(math.Round(120*float64(frame.Width)/float64(frame.Height))))
			}
			filter := "select=eq(n\\," + strconv.Itoa(index) + "),scale=" +
				strconv.Itoa(width) + ":" + strconv.Itoa(height) + ":in_range=full:out_range=full"
			cmd := exec.CommandContext(ctx, ffmpegBin, "-v", "error", "-noautorotate", "-i", clip.target,
				"-map", "0:V:0", "-vf", filter, "-frames:v", "1", "-pix_fmt", "yuv444p10le", "-f", "rawvideo", "-")
			hideCommandWindow(cmd)
			pixels, err := cmd.Output()
			if err != nil {
				return err
			}
			img, err := metadata.srgb(pixels, width, height)
			if err != nil {
				return err
			}
			return writeSeekThumbJPEG(output, img)
		}
		break
	}
	return errors.New("预览帧缺少 Dolby Vision RPU 色彩数据")
}

// srgb 按 RPU 的曲线和矩阵将 P5 信号还原为线性 BT.2020，再复用 HDR 缩略图的 SDR 映射。
func (m seekThumbDolbyMetadata) srgb(pixels []byte, width, height int) (*image.RGBA, error) {
	size := width * height
	if len(pixels) != size*6 || len(m.Components) != 3 || m.Depth != 10 || m.Exponent < 0 || m.Exponent > 62 {
		return nil, errors.New("不支持的 Dolby Vision 预览帧格式")
	}
	nonlinear, err1 := seekThumbDolbyNumbers(m.Nonlinear, 1)
	offset, err2 := seekThumbDolbyNumbers(m.Offset, 1)
	linear, err3 := seekThumbDolbyNumbers(m.Linear, 1)
	if err1 != nil || err2 != nil || err3 != nil || len(nonlinear) != 9 || len(offset) != 3 || len(linear) != 9 {
		return nil, errors.New("Dolby Vision 预览帧缺少有效的色彩矩阵")
	}

	const sampleMax = 1023
	var curves [3]seekThumbDolbyCurve
	for i, component := range m.Components {
		pivots, err := seekThumbDolbyNumbers(component.Pivots, sampleMax)
		if err != nil || len(component.Pieces) == 0 || len(pivots) != len(component.Pieces)+1 {
			return nil, errors.New("无效的 Dolby Vision 重塑曲线")
		}
		curves[i].pivots = pivots
		divisor := math.Ldexp(1, m.Exponent)
		for _, piece := range component.Pieces {
			var raw string
			switch piece.Method {
			case 0:
				raw = piece.Poly
			case 1:
				raw = piece.MMR
			default:
				return nil, errors.New("未知的 Dolby Vision 重塑方式")
			}
			coefficients, err := seekThumbDolbyNumbers(raw, divisor)
			mmr := piece.Method == 1
			if err != nil || len(coefficients) == 0 || (!mmr && len(coefficients) > 3) ||
				(mmr && (len(coefficients)%7 != 0 || len(coefficients) > 21)) {
				return nil, errors.New("无效的 Dolby Vision 重塑系数")
			}
			curves[i].pieces = append(curves[i].pieces, seekThumbDolbyPiece{
				coefficients: coefficients,
				constant:     float64(piece.MMRConstant) / divisor,
				mmr:          mmr,
			})
		}
	}

	// Dolby Vision 的线性输出是 BT.2020 参考的 HPE LMS。
	lmsToRGB := []float64{
		3.0643967679, -2.1659612267, 0.1015574149,
		-0.6561313054, 1.7855694130, -0.1294395103,
		0.0173606335, -0.0472445316, 1.0298894700,
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < size; i++ {
		var signal, reshaped [3]float64
		for c, curve := range curves {
			at := (c*size + i) * 2
			sample := float64(binary.LittleEndian.Uint16(pixels[at:])) / sampleMax
			signal[c] = min(curve.pivots[len(curve.pivots)-1], max(curve.pivots[0], sample))
		}
		for c, curve := range curves {
			reshaped[c] = curve.evaluate(c, signal) - offset[c]
		}
		pq := seekThumbDolbyMultiply(nonlinear, reshaped)
		lms := seekThumbDolbyMultiply(linear, [3]float64{pqToLinear(pq[0]), pqToLinear(pq[1]), pqToLinear(pq[2])})
		rgb := seekThumbDolbyMultiply(lmsToRGB, lms)
		img.SetRGBA(i%width, i/width, seekThumbSDRPixel(rgb[0], rgb[1], rgb[2]))
	}
	return img, nil
}

// evaluate 按当前分段应用 RPU 多项式或多元回归，输出归一化的非线性分量。
func (c seekThumbDolbyCurve) evaluate(component int, signal [3]float64) float64 {
	value := signal[component]
	index := 0
	for index+1 < len(c.pieces) && value >= c.pivots[index+1] {
		index++
	}
	piece := c.pieces[index]
	coef := piece.coefficients
	result := piece.constant
	if piece.mmr {
		x, y, z := signal[0], signal[1], signal[2]
		terms := [7]float64{x, y, z, x * y, x * z, y * z, x * y * z}
		powers := terms
		for order := 0; order < len(coef)/7; order++ {
			for i, power := range powers {
				result += coef[order*7+i] * power
				powers[i] *= terms[i]
			}
		}
	} else {
		result = 0
		for i := len(coef) - 1; i >= 0; i-- {
			result = result*value + coef[i]
		}
	}
	return min(1, max(0, result))
}

// seekThumbDolbyMultiply 应用按行排列的三通道色彩转换矩阵。
func seekThumbDolbyMultiply(matrix []float64, value [3]float64) [3]float64 {
	return [3]float64{
		matrix[0]*value[0] + matrix[1]*value[1] + matrix[2]*value[2],
		matrix[3]*value[0] + matrix[4]*value[1] + matrix[5]*value[2],
		matrix[6]*value[0] + matrix[7]*value[1] + matrix[8]*value[2],
	}
}
