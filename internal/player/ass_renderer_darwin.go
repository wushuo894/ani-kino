//go:build darwin

package player

import (
	"bytes"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// assImage 对应 libass 的 ASS_Image 公共 ABI。最后一行不包含额外步长填充。
type assImage struct {
	w, h, stride int32
	bitmap       *byte
	color        uint32
	x, y         int32
	next         *assImage
}

type assAPI struct {
	libraryInit  func() uintptr
	libraryDone  func(uintptr)
	rendererInit func(uintptr) uintptr
	rendererDone func(uintptr)
	readMemory   func(uintptr, *byte, uintptr, uintptr) uintptr
	newTrack     func(uintptr) uintptr
	processData  func(uintptr, *byte, int32)
	freeTrack    func(uintptr)
	addFont      func(uintptr, string, *byte, int32)
	extractFonts func(uintptr, int32)
	setFrameSize func(uintptr, int32, int32)
	setStorage   func(uintptr, int32, int32)
	setFonts     func(uintptr, uintptr, string, int32, uintptr, int32)
	setFontScale func(uintptr, float64)
	setCache     func(uintptr, int32, int32)
	render       func(uintptr, uintptr, int64, *int32) *assImage
}

var assLibraries struct {
	sync.Mutex
	byPath map[string]*assAPI
}

// loadSubtitleLibASS 通过公开 ABI 复用已安装的 libass，渲染期间保持动态库引用。
func loadSubtitleLibASS(path string) (*assAPI, error) {
	if path == "" {
		return nil, errors.New("请在「内核与画质」安装含 libass 的播放器资源")
	}
	assLibraries.Lock()
	defer assLibraries.Unlock()
	if api := assLibraries.byPath[path]; api != nil {
		return api, nil
	}
	handle, err := openSharedLib(path)
	if err != nil {
		return nil, errors.New("无法加载 libass 字幕渲染库")
	}
	api := &assAPI{}
	for _, entry := range []struct {
		name string
		fn   any
	}{
		{"ass_library_init", &api.libraryInit}, {"ass_library_done", &api.libraryDone},
		{"ass_renderer_init", &api.rendererInit}, {"ass_renderer_done", &api.rendererDone},
		{"ass_read_memory", &api.readMemory}, {"ass_free_track", &api.freeTrack},
		{"ass_new_track", &api.newTrack}, {"ass_process_data", &api.processData},
		{"ass_add_font", &api.addFont}, {"ass_set_extract_fonts", &api.extractFonts},
		{"ass_set_frame_size", &api.setFrameSize}, {"ass_set_storage_size", &api.setStorage},
		{"ass_set_fonts", &api.setFonts}, {"ass_set_cache_limits", &api.setCache},
		{"ass_render_frame", &api.render},
	} {
		symbol, err := purego.Dlsym(handle, entry.name)
		if err != nil {
			_ = purego.Dlclose(handle)
			return nil, errors.New("已安装的 libass 缺少字幕渲染接口")
		}
		purego.RegisterFunc(entry.fn, symbol)
	}
	if sym, sErr := purego.Dlsym(handle, "ass_set_font_scale"); sErr == nil && sym != 0 {
		purego.RegisterFunc(&api.setFontScale, sym)
	}
	if assLibraries.byPath == nil {
		assLibraries.byPath = make(map[string]*assAPI)
	}
	assLibraries.byPath[path] = api
	return api, nil
}

// canRenderASS 在需要特效字幕时验证动态库可用，失败则选择现有的 libmpv 路径。
func canRenderASS(path string) bool {
	_, err := loadSubtitleLibASS(path)
	return err == nil
}

type assRenderer struct {
	api                      *assAPI
	library, renderer, track uintptr
	frameSize, storageSize   image.Point
	fontScale                float64
	growingFile              string
	growingOffset            int64
	nextRead                 time.Time
	sourceOffsetMS           int64
}

// openASSRenderer 载入原始脚本及字体，由 libass 处理排版、卡拉 OK、绘图和逐帧特效。
func openASSRenderer(input *avASSInput) (*assRenderer, error) {
	if len(input.script) == 0 && input.growingFile == "" {
		return nil, errors.New("ASS/SSA 字幕为空")
	}
	api, err := loadSubtitleLibASS(input.lib)
	if err != nil {
		return nil, err
	}
	r := &assRenderer{
		api: api, library: api.libraryInit(), growingFile: input.growingFile,
		sourceOffsetMS: int64(input.sourceStart * 1000),
	}
	if r.library == 0 {
		return nil, errors.New("创建 libass 字幕库失败")
	}
	r.addFonts(input.fonts)
	api.extractFonts(r.library, 1)
	if input.growingFile != "" {
		r.track = api.newTrack(r.library)
	} else {
		r.track = api.readMemory(r.library, &input.script[0], uintptr(len(input.script)), 0)
	}
	if r.track != 0 {
		r.renderer = api.rendererInit(r.library)
	}
	if r.renderer == 0 {
		r.close()
		return nil, errors.New("无法解析或初始化 ASS/SSA 字幕")
	}
	api.setFonts(r.renderer, 0, "sans-serif", 1, 0, 1)
	api.setCache(r.renderer, 0, 64)
	return r, nil
}

// addFonts 将用户字体与 MKV 附件注册到本次脚本实例，系统缺字时仍可由 CoreText 回退。
func (r *assRenderer) addFonts(dirs []string) {
	for _, dir := range dirs {
		files, _ := os.ReadDir(dir)
		for _, file := range files {
			switch strings.ToLower(filepath.Ext(file.Name())) {
			case ".ttf", ".ttc", ".otf":
			default:
				continue
			}
			info, err := file.Info()
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 32<<20 {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, file.Name()))
			if err == nil && len(raw) > 0 && len(raw) <= 32<<20 {
				r.api.addFont(r.library, file.Name(), &raw[0], int32(len(raw)))
			}
		}
	}
}

// close 由拥有渲染循环的调用方释放 libass 的三层对象。
func (r *assRenderer) close() {
	if r.renderer != 0 {
		r.api.rendererDone(r.renderer)
	}
	if r.track != 0 {
		r.api.freeTrack(r.track)
	}
	r.api.libraryDone(r.library)
}

// setFontScale 实时调整 libass 字幕字体缩放倍率（0.5 ~ 2.0）。
func (r *assRenderer) setFontScale(scale float64) bool {
	if r == nil || r.api == nil || r.api.setFontScale == nil || r.renderer == 0 {
		return false
	}
	if scale < 0.5 || scale > 2.0 {
		scale = 1.0
	}
	if r.fontScale == scale {
		return false
	}
	r.fontScale = scale
	r.api.setFontScale(r.renderer, scale)
	return true
}

// renderAt 只合成发生变化的字幕区域，避免每帧复制整个视频画面。
func (r *assRenderer) renderAt(ms int64, size, storage image.Point) (*image.RGBA, image.Point, bool) {
	r.readGrowingScript()
	resized := r.frameSize != size || r.storageSize != storage
	if resized {
		r.frameSize, r.storageSize = size, storage
		r.api.setFrameSize(r.renderer, int32(size.X), int32(size.Y))
		r.api.setStorage(r.renderer, int32(storage.X), int32(storage.Y))
	}
	var changed int32
	first := r.api.render(r.renderer, r.track, ms+r.sourceOffsetMS, &changed)
	if changed == 0 && !resized {
		return nil, size, false
	}
	return combineASSImages(first, image.Rectangle{Max: size}), size, true
}

// readGrowingScript 将 FFmpeg 已写完的 ASS 行追加到 libass，保留原始时间戳和特效。
func (r *assRenderer) readGrowingScript() {
	if r.growingFile == "" || time.Now().Before(r.nextRead) {
		return
	}
	r.nextRead = time.Now().Add(150 * time.Millisecond)
	const maxScript = 10 << 20
	remaining := maxScript - r.growingOffset
	if remaining <= 0 {
		return
	}
	file, err := os.Open(r.growingFile)
	if err != nil {
		return
	}
	defer file.Close()
	if _, err := file.Seek(r.growingOffset, io.SeekStart); err != nil {
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, remaining))
	if err != nil {
		return
	}
	length := bytes.LastIndexByte(data, '\n') + 1
	if length > 0 {
		r.api.processData(r.track, &data[0], int32(length))
		r.growingOffset += int64(length)
	}
}

// combineASSImages 按 libass 返回的层顺序执行预乘 Alpha 合成，保留阴影及透明渐变。
func combineASSImages(first *assImage, viewport image.Rectangle) *image.RGBA {
	bounds := image.Rectangle{}
	for img := first; img != nil; img = img.next {
		bounds = bounds.Union(img.bounds().Intersect(viewport))
	}
	if bounds.Empty() {
		return nil
	}
	frame := image.NewRGBA(bounds)
	for img := first; img != nil; img = img.next {
		img.blend(frame)
	}
	return frame
}

// bounds 返回 libass 单张遮罩在视频帧中的坐标。
func (img *assImage) bounds() image.Rectangle {
	return image.Rect(int(img.x), int(img.y), int(img.x)+int(img.w), int(img.y)+int(img.h))
}

// blend 将 libass 的覆盖度与 RGBA 颜色中的反向透明度相乘后合成到输出。
func (img *assImage) blend(dst *image.RGBA) {
	rect := img.bounds().Intersect(dst.Rect)
	if rect.Empty() || img.bitmap == nil || img.stride < img.w || img.w <= 0 || img.h <= 0 {
		return
	}
	mask := unsafe.Slice(img.bitmap, int(img.stride)*(int(img.h)-1)+int(img.w))
	color := [3]uint32{img.color >> 24, (img.color >> 16) & 255, (img.color >> 8) & 255}
	opacity := 255 - (img.color & 255)
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		s := (y-int(img.y))*int(img.stride) + rect.Min.X - int(img.x)
		d := dst.PixOffset(rect.Min.X, y)
		for x := rect.Min.X; x < rect.Max.X; x++ {
			a := (uint32(mask[s])*opacity + 127) / 255
			inverse := 255 - a
			for i, c := range color {
				dst.Pix[d+i] = byte((c*a + uint32(dst.Pix[d+i])*inverse + 127) / 255)
			}
			dst.Pix[d+3] = byte(a + (uint32(dst.Pix[d+3])*inverse+127)/255)
			s++
			d += 4
		}
	}
}
