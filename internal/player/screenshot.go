package player

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"strings"

	"github.com/HugoSmits86/nativewebp"
)

// decodeOverlayPNG 解析前端传来的 data:image/png;base64,... 或纯 base64 字符串。
func decodeOverlayPNG(raw string) []byte {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if idx := strings.Index(s, ","); idx >= 0 {
		s = s[idx+1:]
	}
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(data) == 0 {
		return nil
	}
	return data
}

// compositePNGOverlay 将前端透明弹幕 PNG 图层按目标视频帧尺寸双线性缩放并 Alpha 叠加到底图上。
func compositePNGOverlay(base *image.RGBA, overlayPNG []byte) error {
	if base == nil || len(overlayPNG) == 0 {
		return nil
	}
	ovImg, err := png.Decode(bytes.NewReader(overlayPNG))
	if err != nil {
		return fmt.Errorf("解码弹幕叠加层失败：%w", err)
	}
	dstBounds := base.Bounds()
	srcBounds := ovImg.Bounds()
	if dstBounds.Empty() || srcBounds.Empty() {
		return nil
	}
	if srcBounds.Dx() == dstBounds.Dx() && srcBounds.Dy() == dstBounds.Dy() {
		draw.Draw(base, dstBounds, ovImg, srcBounds.Min, draw.Over)
		return nil
	}
	scaled := scaleImageBilinearRGBA(ovImg, dstBounds.Dx(), dstBounds.Dy())
	draw.Draw(base, dstBounds, scaled, scaled.Bounds().Min, draw.Over)
	return nil
}

// scaleImageBilinearRGBA 将源图像双线性缩放为指定宽高，保留完整 Alpha 通道供弹幕文字清晰叠加。
func scaleImageBilinearRGBA(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	// 先转为连续 RGBA 缓存避免重复接口分派
	srcRGBA, ok := src.(*image.RGBA)
	if !ok {
		srcRGBA = image.NewRGBA(image.Rect(0, 0, sw, sh))
		draw.Draw(srcRGBA, srcRGBA.Bounds(), src, sb.Min, draw.Src)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if sw <= 0 || sh <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}
	xScale := float64(sw) / float64(dstW)
	yScale := float64(sh) / float64(dstH)
	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*yScale - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		y1 := y0 + 1
		if y1 >= sh {
			y1 = sh - 1
		}
		fy := sy - float64(y0)
		if fy < 0 {
			fy = 0
		}
		row0 := y0 * srcRGBA.Stride
		row1 := y1 * srcRGBA.Stride
		dstRow := y * dst.Stride
		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*xScale - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			fx := sx - float64(x0)
			if fx < 0 {
				fx = 0
			}
			i00 := row0 + x0*4
			i10 := row0 + x1*4
			i01 := row1 + x0*4
			i11 := row1 + x1*4
			di := dstRow + x*4

			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy
			for c := 0; c < 4; c++ {
				v := float64(srcRGBA.Pix[i00+c])*w00 +
					float64(srcRGBA.Pix[i10+c])*w10 +
					float64(srcRGBA.Pix[i01+c])*w01 +
					float64(srcRGBA.Pix[i11+c])*w11 + 0.5
				if v < 0 {
					v = 0
				} else if v > 255 {
					v = 255
				}
				dst.Pix[di+c] = uint8(v)
			}
		}
	}
	return dst
}

// saveRGBAImage 按用户设置格式（png / jpg / webp）将截图编码写入磁盘。
func saveRGBAImage(fullPath string, img *image.RGBA, ext string) error {
	f, err := os.Create(fullPath)
	if err != nil {
		return err
	}
	defer f.Close()
	switch ext {
	case "jpg":
		return jpeg.Encode(f, img, &jpeg.Options{Quality: 95})
	case "webp":
		return nativewebp.Encode(f, img, nil)
	default:
		return png.Encode(f, img)
	}
}

// loadImageAsRGBA 从已保存的图片文件（png / jpg）读取为可编辑的 *image.RGBA。
func loadImageAsRGBA(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba, nil
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return rgba, nil
}
