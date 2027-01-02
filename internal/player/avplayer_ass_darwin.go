//go:build darwin

package player

import (
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"sort"
	"time"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

type avSubtitlePainter interface {
	renderAt(int64, image.Point, image.Point) (*image.RGBA, image.Point, bool)
	close()
}

type avSubtitleOverlay struct {
	renderer  avSubtitlePainter
	stop      chan struct{}
	container objc.ID // 与两个视频层同级，跟随视频旋转和缩放。
	layer     objc.ID // 仅承载当前字幕裁剪图。
}

// newSubtitleOverlay 将 ASS 和位图字幕挂到视频容器顶部，避免被不透明的 MetalFX 画面盖住。
func (p *darwinAVPlayer) newSubtitleOverlay(renderer avSubtitlePainter) *avSubtitleOverlay {
	tx := objc.ID(objc.GetClass("CATransaction"))
	avSend[struct{}](tx, "begin")
	defer avSend[struct{}](tx, "commit")
	avSend[struct{}](tx, "setDisableActions:", true)

	layerClass := objc.ID(objc.GetClass("CALayer"))
	container := avSend[objc.ID](layerClass, "layer")
	layer := avSend[objc.ID](layerClass, "layer")
	// MetalFX 热开启时插在 AVPlayerLayer 正上方，字幕作为最后一个同级层始终在它之上。
	avSend[struct{}](p.videoContainer, "addSublayer:", container)
	avSend[struct{}](container, "setGeometryFlipped:", avSend[bool](p.layer, "isGeometryFlipped"))
	avSend[struct{}](container, "addSublayer:", layer)
	layoutAVVideoLayer(container, avSend[nsRect](p.videoContainer, "bounds").Size, p.rotateDeg)
	return &avSubtitleOverlay{renderer: renderer, stop: make(chan struct{}), container: container, layer: layer}
}

// replaceSubtitleOverlay 在主线程替换透明字幕层，旧渲染器由其协程释放。
func (p *darwinAVPlayer) replaceSubtitleOverlay(renderer avSubtitlePainter) {
	if old := p.subtitleOverlay; old != nil {
		close(old.stop)
		avSend[struct{}](old.container, "removeFromSuperlayer")
		p.subtitleOverlay = nil
	}
	if renderer == nil {
		return
	}
	overlay := p.newSubtitleOverlay(renderer)
	p.subtitleOverlay = overlay
	go p.renderSubtitleOverlay(overlay)
}

// setSubtitleInset 记录底部控制栏占用的窗口点数，由字幕渲染循环读取。
func (p *darwinAVPlayer) setSubtitleInset(inset int) {
	p.subtitleInset.Store(int64(inset))
}

// renderSubtitleOverlay 根据 AVPlayer 媒体时钟渲染字幕，拖动、暂停及变速均使用同一时间轴。
func (p *darwinAVPlayer) renderSubtitleOverlay(overlay *avSubtitleOverlay) {
	defer overlay.renderer.close()
	ticker := time.NewTicker(time.Second / 30)
	defer ticker.Stop()
	var frame *image.RGBA
	var frameSize image.Point
	var lastRect nsRect
	var lastInset int64
	for {
		select {
		case <-overlay.stop:
			return
		case <-ticker.C:
		}
		var rect nsRect
		var size, storage image.Point
		var milliseconds int64
		onAVMain(func() {
			if p.subtitleOverlay != overlay {
				return
			}
			rect = avSend[nsRect](p.layer, "videoRect")
			if rect.Size.Width <= 0 || rect.Size.Height <= 0 {
				return
			}
			dpi := max(1, avSend[float64](p.window, "backingScaleFactor"))
			scale := min(dpi, 1920/rect.Size.Width, 1080/rect.Size.Height)
			size = image.Pt(max(1, int(math.Round(rect.Size.Width*scale))), max(1, int(math.Round(rect.Size.Height*scale))))
			video := avSend[nsSize](p.item, "presentationSize")
			storage = image.Pt(max(1, int(video.Width)), max(1, int(video.Height)))
			milliseconds = int64(math.Round(avSend[avTime](p.player, "currentTime").seconds() * 1000))
			if p.streamTimeline != nil {
				milliseconds += int64(math.Round(p.streamTimeline.origin * 1000))
			}
			milliseconds -= p.subDelayMs.Load()
		})
		if size.X == 0 {
			continue
		}
		if ar, ok := overlay.renderer.(*assRenderer); ok {
			scale := math.Float64frombits(p.subScaleBits.Load())
			if scale <= 0 {
				scale = 1.0
			}
			ar.setFontScale(scale)
		}
		rendered, coords, changed := overlay.renderer.renderAt(milliseconds, size, storage)
		if changed {
			frame, frameSize = rendered, coords
		}
		inset := p.subtitleInset.Load()
		if changed || rect != lastRect || inset != lastInset {
			lastRect, lastInset = rect, inset
			onAVMain(func() {
				if p.subtitleOverlay == overlay {
					p.showSubtitleFrame(overlay.layer, frame, rect, frameSize, float64(inset))
				}
			})
		}
	}
}

// showSubtitleFrame 把字幕裁剪图按视频实际显示区域定位，黑边或全屏切换时保持原坐标。
func (p *darwinAVPlayer) showSubtitleFrame(layer objc.ID, frame *image.RGBA, video nsRect, size image.Point, inset float64) {
	transaction := objc.ID(objc.GetClass("CATransaction"))
	avSend[struct{}](transaction, "begin")
	defer avSend[struct{}](transaction, "commit")
	avSend[struct{}](transaction, "setDisableActions:", true)
	if frame == nil {
		avSend[struct{}](layer, "setContents:", objc.ID(0))
		return
	}
	w, h := frame.Rect.Dx(), frame.Rect.Dy()
	colorSpace := avSend[objc.ID](objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", "NSDeviceRGBColorSpace")
	bitmap := avSend[objc.ID](objc.ID(objc.GetClass("NSBitmapImageRep")), "alloc")
	bitmap = avSend[objc.ID](bitmap,
		"initWithBitmapDataPlanes:pixelsWide:pixelsHigh:bitsPerSample:samplesPerPixel:hasAlpha:isPlanar:colorSpaceName:bitmapFormat:bytesPerRow:bitsPerPixel:",
		uintptr(0), w, h, 8, 4, true, false, colorSpace, uintptr(0), frame.Stride, 32)
	if bitmap == 0 {
		return
	}
	defer avSend[struct{}](bitmap, "release")
	data := avSend[*byte](bitmap, "bitmapData")
	if data == nil {
		return
	}
	copy(unsafe.Slice(data, len(frame.Pix)), frame.Pix)
	sx, sy := video.Size.Width/float64(size.X), video.Size.Height/float64(size.Y)
	y := float64(size.Y - frame.Rect.Max.Y)
	if avSend[bool](p.layer, "isGeometryFlipped") {
		y = float64(frame.Rect.Min.Y)
	}
	rect := nsRect{
		Origin: nsPoint{X: video.Origin.X + float64(frame.Rect.Min.X)*sx, Y: video.Origin.Y + y*sy},
		Size:   nsSize{Width: float64(w) * sx, Height: float64(h) * sy},
	}
	if inset > 0 && p.videoContainer != 0 {
		rect = p.raiseSubtitleFrame(rect, inset)
	}
	avSend[struct{}](layer, "setFrame:", rect)
	avSend[struct{}](layer, "setContents:", avSend[objc.ID](bitmap, "CGImage"))
}

// raiseSubtitleFrame 在窗口坐标内避开控制栏，再转换回字幕层坐标，兼容黑边和旋转。
func (p *darwinAVPlayer) raiseSubtitleFrame(rect nsRect, inset float64) nsRect {
	container := p.videoContainer
	windowRect := avSend[nsRect](p.layer, "convertRect:toLayer:", rect, container)
	bounds := avSend[nsRect](container, "bounds")
	above, below := bounds.Size.Height-windowRect.Origin.Y-windowRect.Size.Height, windowRect.Origin.Y
	direction := 1.0
	if avSend[bool](container, "isGeometryFlipped") {
		above, below = below, above
		direction = -1
	}
	move := max(0, min(inset-below, above))
	if move > 0 {
		from := windowRect.Origin
		to := nsPoint{X: from.X, Y: from.Y + direction*move}
		from = avSend[nsPoint](p.layer, "convertPoint:fromLayer:", from, container)
		to = avSend[nsPoint](p.layer, "convertPoint:fromLayer:", to, container)
		rect.Origin.X += to.X - from.X
		rect.Origin.Y += to.Y - from.Y
	}
	return rect
}

// frameAt 线程安全地按毫秒时间戳二分查找当前应显示的位图帧路径及其索引。
func (s *bitmapSubtitle) frameAt(ms int64) (file string, index int) {
	if s == nil {
		return "", -1
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := sort.Search(len(s.frames), func(i int) bool { return s.frames[i].ms > ms }) - 1
	if idx < 0 {
		return "", -1
	}
	return s.frames[idx].file, idx
}

type avBitmapPainter struct {
	subtitle *bitmapSubtitle
	index    int
	lastFile string
}

// renderAt 只在字幕位图时间段切换时解码透明 PNG，跳转及增量帧追加后自动定位到对应画面。
func (r *avBitmapPainter) renderAt(ms int64, _, _ image.Point) (*image.RGBA, image.Point, bool) {
	filePath, index := r.subtitle.frameAt(ms)
	if index == r.index && filePath == r.lastFile {
		return nil, image.Point{}, false
	}
	r.index = index
	r.lastFile = filePath
	if index < 0 || filePath == "" {
		return nil, image.Point{}, true
	}
	file, err := os.Open(filePath)
	if err != nil {
		return nil, image.Point{}, true
	}
	defer file.Close()
	config, err := png.DecodeConfig(file)
	if err != nil || config.Width > 8192 || config.Height > 4320 {
		return nil, image.Point{}, true
	}
	if _, err := file.Seek(0, 0); err != nil {
		return nil, image.Point{}, true
	}
	img, err := png.Decode(file)
	if err != nil {
		return nil, image.Point{}, true
	}
	frame := image.NewRGBA(img.Bounds())
	draw.Draw(frame, frame.Rect, img, img.Bounds().Min, draw.Src)
	return frame, frame.Rect.Size(), true
}

// close 删除本次选择对应的位图帧缓存。
func (r *avBitmapPainter) close() { r.subtitle.close() }
