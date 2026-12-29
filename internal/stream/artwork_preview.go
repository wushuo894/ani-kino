package stream

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// artworkPreviewEdge 为首页的不同展示位置返回固定的预览尺寸。
func artworkPreviewEdge(r *http.Request) int {
	switch r.URL.Query().Get("preview") {
	case "poster":
		return 480
	case "card":
		return 640
	case "backdrop":
		return 1280
	default:
		return 0
	}
}

// serveArtworkPreview 为首页预览读写独立缓存，复用原图的读取和下载。
func (s *Server) serveArtworkPreview(w http.ResponseWriter, r *http.Request, original string, edge int, load func(context.Context) ([]byte, string, error)) {
	// 透传的图片仍按图片沙箱处理，包括缩图失败时返回的 SVG。
	w.Header().Set("Content-Security-Policy", "sandbox")
	name := fmt.Sprintf("%s.preview-%d.img", strings.TrimSuffix(original, ".img"), edge)
	if serveCachedRemoteFile(w, r, name, "") {
		return
	}
	result := s.imgFlights.DoChan(name, func() (any, error) {
		if data, err := os.ReadFile(name); err == nil && len(data) > 0 {
			return remoteImageResult{data: data, contentType: artworkContentType(data)}, nil
		}
		data, mime, err := load(context.WithoutCancel(r.Context()))
		if err != nil {
			return nil, err
		}
		// 限制首屏同时解码的原图数量，避免多个媒体库集中消耗内存。
		s.artworkSem <- struct{}{}
		preview, previewMIME := resizeArtwork(data, edge)
		<-s.artworkSem
		if len(preview) > 0 {
			s.writeRemoteFileCache(name, preview)
			return remoteImageResult{data: preview, contentType: previewMIME}, nil
		}
		return remoteImageResult{data: data, contentType: mime}, nil
	})
	select {
	case shared := <-result:
		var picture remoteImageResult
		if shared.Err == nil {
			picture = shared.Val.(remoteImageResult)
		}
		writeRemoteFileResponse(w, picture.data, picture.contentType, shared.Err)
	case <-r.Context().Done():
	}
}

// tryLocalArtworkPreview 按本地图片的修改时间和大小区分预览缓存。
func (s *Server) tryLocalArtworkPreview(w http.ResponseWriter, r *http.Request, target string, edge int) bool {
	switch strings.ToLower(filepath.Ext(target)) {
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		return false
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 || info.Size() == 0 {
		return false
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("local-artwork:%s:%d:%d", target, info.ModTime().UnixNano(), info.Size())))
	original := filepath.Join(s.cacheDir, fmt.Sprintf("%x.img", key))
	s.serveArtworkPreview(w, r, original, edge, func(context.Context) ([]byte, string, error) {
		data, err := os.ReadFile(target)
		return data, artworkContentType(data), err
	})
	return true
}

// artworkContentType 识别通用 MIME 检测可能漏掉的图片格式。
func artworkContentType(data []byte) string {
	if isSVGImage(data) {
		return "image/svg+xml"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	if len(data) >= 12 && string(data[4:8]) == "ftyp" && (string(data[8:12]) == "avif" || string(data[8:12]) == "avis") {
		return "image/avif"
	}
	return http.DetectContentType(data)
}

// resizeArtwork 缩放静态图片并保留透明度，动态图片交给原图路径。
func resizeArtwork(data []byte, edge int) ([]byte, string) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 24_000_000 {
		return nil, ""
	}
	switch format {
	case "jpeg":
	case "png", "webp":
		if isAnimatedArtwork(data, format) {
			return nil, ""
		}
	default:
		return nil, ""
	}
	long := max(cfg.Width, cfg.Height)
	if long <= edge {
		return nil, ""
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ""
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, cfg.Width*edge/long), max(1, cfg.Height*edge/long)))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var buf bytes.Buffer
	mime := "image/jpeg"
	if dst.Opaque() {
		err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82})
	} else {
		mime = "image/png"
		err = png.Encode(&buf, dst)
	}
	if err != nil || buf.Len() >= len(data) {
		return nil, ""
	}
	return buf.Bytes(), mime
}

// isAnimatedArtwork 检查 WebP 动画标志或图像数据前的 APNG 控制块。
func isAnimatedArtwork(data []byte, format string) bool {
	if format == "webp" {
		return len(data) >= 21 && string(data[12:16]) == "VP8X" && data[20]&2 != 0
	}
	for offset := 8; offset+12 <= len(data); {
		size := int64(binary.BigEndian.Uint32(data[offset:]))
		switch string(data[offset+4 : offset+8]) {
		case "acTL":
			return true
		case "IDAT":
			return false
		}
		next := int64(offset) + 12 + size
		if next > int64(len(data)) {
			break
		}
		offset = int(next)
	}
	return false
}
