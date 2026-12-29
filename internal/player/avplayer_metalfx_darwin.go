//go:build darwin

package player

import (
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// Metal / CoreVideo / MetalFX 常用常量（macOS arm64 / amd64 ABI 稳定）。
const (
	mtlPixelFormatBGRA8Unorm    uint64 = 80
	mtlTextureUsageShaderRead   uint64 = 1
	mtlTextureUsageShaderWrite  uint64 = 2
	mtlTextureUsageRenderTarget uint64 = 4
	mtlStorageModePrivate       uint64 = 2

	mtlfxColorModePerceptual uint64 = 0
	cvPixelFormat32BGRA      uint32 = 0x42475241 // 'BGRA'
)

var avMetalFXRuntime struct {
	once      sync.Once
	ready     bool
	supported bool

	createDefaultDevice func() objc.ID
	caCurrentMediaTime  func() float64

	cgColorSpaceCreateWithName func(name objc.ID) uintptr
	cgColorSpaceCreateDevice   func() uintptr
	cgColorSpaceRelease        func(cs uintptr)
	cfRelease                  func(ref uintptr)

	cvMetalCacheCreate    func(allocator uintptr, cacheAttrs uintptr, metalDevice objc.ID, texAttrs uintptr, outCache *uintptr) int32
	cvMetalCacheCreateTex func(allocator uintptr, cache uintptr, srcBuf uintptr, texAttrs uintptr, pixelFmt uint64, width, height, planeIdx uintptr, outTex *uintptr) int32
	cvMetalTexGetTexture  func(cvTex uintptr) objc.ID
	cvMetalCacheFlush     func(cache uintptr, options uint64)
	cvPixelBufferRetain   func(pb uintptr) uintptr
	cvPixelBufferMetalKey objc.ID
	cgColorSpaceSRGBName  objc.ID

	ciImageColorSpaceKey   objc.ID
	ciContextWorkSpaceKey  objc.ID
	ciContextCacheInterKey objc.ID
	ciInputImageKey        objc.ID
	ciInputBrightnessKey   objc.ID
	ciInputContrastKey     objc.ID
	ciInputSaturationKey   objc.ID

	metalFXDescClass objc.Class
}

func initAVMetalFXRuntime() {
	avMetalFXRuntime.once.Do(func() {
		metalLib, err := purego.Dlopen("/System/Library/Frameworks/Metal.framework/Metal", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		qcLib, err := purego.Dlopen("/System/Library/Frameworks/QuartzCore.framework/QuartzCore", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		cvLib, err := purego.Dlopen("/System/Library/Frameworks/CoreVideo.framework/CoreVideo", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		ciLib, err := purego.Dlopen("/System/Library/Frameworks/CoreImage.framework/CoreImage", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		cgLib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}

		loadSym := func(lib uintptr, name string) objc.ID {
			if sym, err := purego.Dlsym(lib, name); err == nil && sym != 0 {
				return readObjCGlobalID(sym)
			}
			return 0
		}

		purego.RegisterLibFunc(&avMetalFXRuntime.createDefaultDevice, metalLib, "MTLCreateSystemDefaultDevice")
		purego.RegisterLibFunc(&avMetalFXRuntime.caCurrentMediaTime, qcLib, "CACurrentMediaTime")
		purego.RegisterLibFunc(&avMetalFXRuntime.cgColorSpaceCreateWithName, cgLib, "CGColorSpaceCreateWithName")
		purego.RegisterLibFunc(&avMetalFXRuntime.cgColorSpaceCreateDevice, cgLib, "CGColorSpaceCreateDeviceRGB")
		purego.RegisterLibFunc(&avMetalFXRuntime.cgColorSpaceRelease, cgLib, "CGColorSpaceRelease")
		purego.RegisterLibFunc(&avMetalFXRuntime.cfRelease, cfLib, "CFRelease")

		purego.RegisterLibFunc(&avMetalFXRuntime.cvMetalCacheCreate, cvLib, "CVMetalTextureCacheCreate")
		purego.RegisterLibFunc(&avMetalFXRuntime.cvMetalCacheCreateTex, cvLib, "CVMetalTextureCacheCreateTextureFromImage")
		purego.RegisterLibFunc(&avMetalFXRuntime.cvMetalTexGetTexture, cvLib, "CVMetalTextureGetTexture")
		purego.RegisterLibFunc(&avMetalFXRuntime.cvMetalCacheFlush, cvLib, "CVMetalTextureCacheFlush")
		purego.RegisterLibFunc(&avMetalFXRuntime.cvPixelBufferRetain, cvLib, "CVPixelBufferRetain")

		avMetalFXRuntime.cvPixelBufferMetalKey = loadSym(cvLib, "kCVPixelBufferMetalCompatibilityKey")
		avMetalFXRuntime.cgColorSpaceSRGBName = loadSym(cgLib, "kCGColorSpaceSRGB")

		avMetalFXRuntime.ciImageColorSpaceKey = loadSym(ciLib, "kCIImageColorSpace")
		avMetalFXRuntime.ciContextWorkSpaceKey = loadSym(ciLib, "kCIContextWorkingColorSpace")
		avMetalFXRuntime.ciContextCacheInterKey = loadSym(ciLib, "kCIContextCacheIntermediates")
		avMetalFXRuntime.ciInputImageKey = loadSym(ciLib, "kCIInputImageKey")
		avMetalFXRuntime.ciInputBrightnessKey = loadSym(ciLib, "kCIInputBrightnessKey")
		avMetalFXRuntime.ciInputContrastKey = loadSym(ciLib, "kCIInputContrastKey")
		avMetalFXRuntime.ciInputSaturationKey = loadSym(ciLib, "kCIInputSaturationKey")

		avMetalFXRuntime.ready = avMetalFXRuntime.createDefaultDevice != nil && avMetalFXRuntime.cvMetalCacheCreate != nil

		// 动态加载 macOS 13+ MetalFX.framework，旧系统不存在时平滑降级为仅色彩微调。
		if _, err := purego.Dlopen("/System/Library/Frameworks/MetalFX.framework/MetalFX", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err == nil {
			if cls := objc.GetClass("MTLFXSpatialScalerDescriptor"); cls != 0 {
				avMetalFXRuntime.metalFXDescClass = cls
				if dev := avMetalFXRuntime.createDefaultDevice(); dev != 0 {
					avMetalFXRuntime.supported = avSend[bool](objc.ID(cls), "supportsDevice:", dev)
					avSend[struct{}](dev, "release")
				}
			}
		}
	})
}

// AVMetalFXSupported 返回当前 Mac 是否支持 Apple MetalFX 硬件空间超分。
func AVMetalFXSupported() bool {
	initAVMetalFXRuntime()
	return avMetalFXRuntime.supported
}

type avMetalFXParams struct {
	upscale    bool
	brightness int
	contrast   int
	saturation int
	gamma      int
	aspectMode string
	rotateDeg  int
	mirror     bool
}

func (p avMetalFXParams) active() bool {
	return p.upscale || p.brightness != 0 || p.contrast != 0 || p.saturation != 0 || p.gamma != 0
}

type metalFXHandle = *avMetalFXSession

// avMetalFXSession 封装按需挂载的 CAMetalLayer + AVPlayerItemVideoOutput + MetalFX/CoreImage 管线。
type avMetalFXSession struct {
	item        objc.ID
	view        objc.ID
	playerLayer objc.ID
	videoOutput objc.ID
	metalLayer  objc.ID

	device           objc.ID
	commandQueue     objc.ID
	textureCache     uintptr
	ciContext        objc.ID
	renderColorSpace uintptr

	spatialScaler objc.ID
	scalerInW     uint64
	scalerInH     uint64
	scalerOutW    uint64
	scalerOutH    uint64

	colorTex       objc.ID
	upscaledTex    objc.ID
	lastBuffer     uintptr
	hasDrawn       bool
	lastViewBounds nsRect
	lastScale      float64

	mu          sync.Mutex
	params      avMetalFXParams
	forceRedraw bool

	stopped atomic.Bool
	stopCh  chan struct{}
}

func nsNumberDouble(v float64) objc.ID {
	return avSend[objc.ID](objc.ID(objc.GetClass("NSNumber")), "numberWithDouble:", v)
}

func nsNumberBool(v bool) objc.ID {
	return avSend[objc.ID](objc.ID(objc.GetClass("NSNumber")), "numberWithBool:", v)
}

func nsNumberUint32(v uint32) objc.ID {
	return avSend[objc.ID](objc.ID(objc.GetClass("NSNumber")), "numberWithUnsignedInt:", v)
}

func nsString(s string) objc.ID {
	return avSend[objc.ID](objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", s)
}

func newAVMetalFXSessionLocked(item, view, playerLayer objc.ID, params avMetalFXParams) *avMetalFXSession {
	initAVMetalFXRuntime()
	if !avMetalFXRuntime.ready || item == 0 || view == 0 || playerLayer == 0 {
		return nil
	}
	backing := avSend[objc.ID](playerLayer, "superlayer")
	if backing == 0 {
		return nil
	}
	device := avMetalFXRuntime.createDefaultDevice()
	if device == 0 {
		return nil
	}
	queue := avSend[objc.ID](device, "newCommandQueue")
	if queue == 0 {
		avSend[struct{}](device, "release")
		return nil
	}
	var cache uintptr
	if ret := avMetalFXRuntime.cvMetalCacheCreate(0, 0, device, 0, &cache); ret != 0 || cache == 0 {
		avSend[struct{}](queue, "release")
		avSend[struct{}](device, "release")
		return nil
	}

	var cs uintptr
	if avMetalFXRuntime.cgColorSpaceSRGBName != 0 {
		cs = avMetalFXRuntime.cgColorSpaceCreateWithName(avMetalFXRuntime.cgColorSpaceSRGBName)
	}
	if cs == 0 {
		cs = avMetalFXRuntime.cgColorSpaceCreateDevice()
	}

	ciOpts := avSend[objc.ID](objc.ID(objc.GetClass("NSMutableDictionary")), "dictionaryWithCapacity:", 2)
	if avMetalFXRuntime.ciContextWorkSpaceKey != 0 && cs != 0 {
		avSend[struct{}](ciOpts, "setObject:forKey:", objc.ID(cs), avMetalFXRuntime.ciContextWorkSpaceKey)
	}
	if avMetalFXRuntime.ciContextCacheInterKey != 0 {
		avSend[struct{}](ciOpts, "setObject:forKey:", nsNumberBool(false), avMetalFXRuntime.ciContextCacheInterKey)
	}
	ciCtx := avSend[objc.ID](objc.ID(objc.GetClass("CIContext")), "contextWithMTLCommandQueue:options:", queue, ciOpts)
	if ciCtx == 0 {
		if cs != 0 {
			avMetalFXRuntime.cgColorSpaceRelease(cs)
		}
		avMetalFXRuntime.cfRelease(cache)
		avSend[struct{}](queue, "release")
		avSend[struct{}](device, "release")
		return nil
	}
	avSend[objc.ID](ciCtx, "retain")

	// 32BGRA 硬件零拷贝格式，与 MetalFX / CoreImage 100% 兼容且色彩准确。
	pbAttrs := avSend[objc.ID](objc.ID(objc.GetClass("NSMutableDictionary")), "dictionaryWithCapacity:", 2)
	avSend[struct{}](pbAttrs, "setObject:forKey:", nsNumberUint32(cvPixelFormat32BGRA), avExtrasRuntime.pixelFmtKey)
	if avMetalFXRuntime.cvPixelBufferMetalKey != 0 {
		avSend[struct{}](pbAttrs, "setObject:forKey:", nsNumberBool(true), avMetalFXRuntime.cvPixelBufferMetalKey)
	}
	vo := avSend[objc.ID](avSend[objc.ID](objc.ID(objc.GetClass("AVPlayerItemVideoOutput")), "alloc"), "initWithPixelBufferAttributes:", pbAttrs)
	if vo == 0 {
		avSend[struct{}](ciCtx, "release")
		if cs != 0 {
			avMetalFXRuntime.cgColorSpaceRelease(cs)
		}
		avMetalFXRuntime.cfRelease(cache)
		avSend[struct{}](queue, "release")
		avSend[struct{}](device, "release")
		return nil
	}
	avSend[struct{}](item, "addOutput:", vo)

	metalLayer := avSend[objc.ID](objc.ID(objc.GetClass("CAMetalLayer")), "layer")
	if metalLayer == 0 {
		avSend[struct{}](item, "removeOutput:", vo)
		avSend[struct{}](vo, "release")
		avSend[struct{}](ciCtx, "release")
		if cs != 0 {
			avMetalFXRuntime.cgColorSpaceRelease(cs)
		}
		avMetalFXRuntime.cfRelease(cache)
		avSend[struct{}](queue, "release")
		avSend[struct{}](device, "release")
		return nil
	}
	avSend[objc.ID](metalLayer, "retain")
	avSend[struct{}](metalLayer, "setDevice:", device)
	avSend[struct{}](metalLayer, "setPixelFormat:", mtlPixelFormatBGRA8Unorm)
	avSend[struct{}](metalLayer, "setFramebufferOnly:", false)
	if cs != 0 {
		avSend[struct{}](metalLayer, "setColorspace:", cs)
	}
	black := avSend[objc.ID](objc.ID(objc.GetClass("NSColor")), "blackColor")
	avSend[struct{}](metalLayer, "setBackgroundColor:", avSend[uintptr](black, "CGColor"))
	avSend[struct{}](metalLayer, "setOpaque:", true)
	// 首帧渲染完成前先隐藏 Metal 层，避免切换瞬间短暂闪黑。
	avSend[struct{}](metalLayer, "setHidden:", true)
	avSend[struct{}](backing, "insertSublayer:above:", metalLayer, playerLayer)

	s := &avMetalFXSession{
		item:             item,
		view:             view,
		playerLayer:      playerLayer,
		videoOutput:      vo,
		metalLayer:       metalLayer,
		device:           device,
		commandQueue:     queue,
		textureCache:     cache,
		ciContext:        ciCtx,
		renderColorSpace: cs,
		params:           params,
		forceRedraw:      true,
		stopCh:           make(chan struct{}),
	}
	s.applyLayerTransformLocked(params)

	go s.renderLoop()
	return s
}

func (s *avMetalFXSession) renderLoop() {
	ticker := time.NewTicker(16 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			if s.stopped.Load() {
				return
			}
			onAVMain(func() {
				if s.stopped.Load() {
					return
				}
				s.tickMainLocked()
			})
		}
	}
}

// backingScale 返回当前窗口所处屏幕的点到像素倍率。
func (s *avMetalFXSession) backingScale() float64 {
	if win := avSend[objc.ID](s.view, "window"); win != 0 {
		return max(1, avSend[float64](win, "backingScaleFactor"))
	}
	return 1
}

// applyLayerTransformLocked 用窗口点坐标定位 Metal 图层，纹理像素尺寸单独处理。
func (s *avMetalFXSession) applyLayerTransformLocked(p avMetalFXParams) {
	if s.metalLayer == 0 || s.view == 0 {
		return
	}
	vb := avSend[nsRect](s.view, "bounds")
	scale := s.backingScale()
	s.lastViewBounds, s.lastScale = vb, scale

	tx := objc.ID(objc.GetClass("CATransaction"))
	avSend[struct{}](tx, "begin")
	avSend[struct{}](tx, "setDisableActions:", true)
	avSend[struct{}](s.metalLayer, "setContentsScale:", scale)
	avSend[struct{}](s.metalLayer, "setAnchorPoint:", nsPoint{X: 0.5, Y: 0.5})

	// 与 AVPlayerLayer 对齐：水平镜像已由宿主 backing 层承担，此处只同步 bounds / position 与旋转。
	deg := normalizeVideoRotate(p.rotateDeg)
	rad := -float64(deg) * math.Pi / 180.0
	if avSend[bool](s.metalLayer, "isGeometryFlipped") {
		rad = -rad
	}
	kRotZ := nsString("transform.rotation.z")
	avSend[struct{}](s.metalLayer, "setValue:forKeyPath:", nsNumberDouble(0.0), kRotZ)
	if deg == 90 || deg == 270 {
		avSend[struct{}](s.metalLayer, "setAutoresizingMask:", uint32(0))
		avSend[struct{}](s.metalLayer, "setBounds:", nsRect{Size: nsSize{Width: vb.Size.Height, Height: vb.Size.Width}})
	} else {
		avSend[struct{}](s.metalLayer, "setBounds:", nsRect{Size: vb.Size})
		avSend[struct{}](s.metalLayer, "setAutoresizingMask:", uint32(avLayerSizeMask))
	}
	avSend[struct{}](s.metalLayer, "setPosition:", nsPoint{X: vb.Size.Width / 2, Y: vb.Size.Height / 2})
	if deg != 0 {
		avSend[struct{}](s.metalLayer, "setValue:forKeyPath:", nsNumberDouble(rad), kRotZ)
	}
	avSend[struct{}](tx, "commit")
}

func (s *avMetalFXSession) ensureTempTexLocked(slot *objc.ID, w, h uint64) objc.ID {
	if *slot != 0 &&
		avSend[uint64](*slot, "width") == w &&
		avSend[uint64](*slot, "height") == h {
		return *slot
	}
	if *slot != 0 {
		avSend[struct{}](*slot, "release")
		*slot = 0
	}
	desc := avSend[objc.ID](
		objc.ID(objc.GetClass("MTLTextureDescriptor")),
		"texture2DDescriptorWithPixelFormat:width:height:mipmapped:",
		mtlPixelFormatBGRA8Unorm, w, h, false,
	)
	if desc == 0 {
		return 0
	}
	avSend[struct{}](desc, "setUsage:", mtlTextureUsageShaderRead|mtlTextureUsageShaderWrite|mtlTextureUsageRenderTarget)
	avSend[struct{}](desc, "setStorageMode:", mtlStorageModePrivate)
	*slot = avSend[objc.ID](s.device, "newTextureWithDescriptor:", desc)
	return *slot
}

func (s *avMetalFXSession) ensureSpatialScalerLocked(inW, inH, outW, outH uint64) objc.ID {
	if !avMetalFXRuntime.supported || avMetalFXRuntime.metalFXDescClass == 0 {
		return 0
	}
	if s.spatialScaler != 0 &&
		s.scalerInW == inW && s.scalerInH == inH &&
		s.scalerOutW == outW && s.scalerOutH == outH {
		return s.spatialScaler
	}
	if s.spatialScaler != 0 {
		avSend[struct{}](s.spatialScaler, "release")
		s.spatialScaler = 0
	}
	desc := avSend[objc.ID](avSend[objc.ID](objc.ID(avMetalFXRuntime.metalFXDescClass), "alloc"), "init")
	if desc == 0 {
		return 0
	}
	defer avSend[struct{}](desc, "release")
	avSend[struct{}](desc, "setInputWidth:", inW)
	avSend[struct{}](desc, "setInputHeight:", inH)
	avSend[struct{}](desc, "setOutputWidth:", outW)
	avSend[struct{}](desc, "setOutputHeight:", outH)
	avSend[struct{}](desc, "setColorTextureFormat:", mtlPixelFormatBGRA8Unorm)
	avSend[struct{}](desc, "setOutputTextureFormat:", mtlPixelFormatBGRA8Unorm)
	avSend[struct{}](desc, "setColorProcessingMode:", mtlfxColorModePerceptual)
	scaler := avSend[objc.ID](desc, "newSpatialScalerWithDevice:", s.device)
	if scaler == 0 {
		return 0
	}
	s.spatialScaler = scaler
	s.scalerInW, s.scalerInH = inW, inH
	s.scalerOutW, s.scalerOutH = outW, outH
	return scaler
}

func (s *avMetalFXSession) tickMainLocked() {
	if s.videoOutput == 0 || s.metalLayer == 0 || s.view == 0 {
		return
	}
	s.mu.Lock()
	params := s.params
	force := s.forceRedraw
	s.mu.Unlock()

	// 暂停时也要重绘窗口缩放或跨屏后的当前帧，防止旧纹理沿用上一块屏幕的像素尺寸。
	vb := avSend[nsRect](s.view, "bounds")
	scale := s.backingScale()
	if vb != s.lastViewBounds || scale != s.lastScale {
		s.applyLayerTransformLocked(params)
		force = true
	}

	hostTime := avMetalFXRuntime.caCurrentMediaTime()
	itemTime := avSend[avTime](s.videoOutput, "itemTimeForHostTime:", hostTime)
	hasNew := itemTime.flags&1 != 0 && avSend[bool](s.videoOutput, "hasNewPixelBufferForItemTime:", itemTime)

	var pb uintptr
	if hasNew {
		pb = avSend[uintptr](s.videoOutput, "copyPixelBufferForItemTime:itemTimeForDisplay:", itemTime, uintptr(0))
		if pb != 0 {
			if s.lastBuffer != 0 {
				avExtrasRuntime.cvFree(s.lastBuffer)
			}
			s.lastBuffer = avMetalFXRuntime.cvPixelBufferRetain(pb)
		}
	} else if s.lastBuffer == 0 && s.item != 0 {
		// 暂停状态下刚开启超分或色彩微调时，主动拉取当前时间点帧立即出画。
		curTime := avSend[avTime](s.item, "currentTime")
		if curTime.flags&1 != 0 {
			pb = avSend[uintptr](s.videoOutput, "copyPixelBufferForItemTime:itemTimeForDisplay:", curTime, uintptr(0))
			if pb != 0 {
				s.lastBuffer = avMetalFXRuntime.cvPixelBufferRetain(pb)
			}
		}
	} else if force && s.lastBuffer != 0 {
		pb = avMetalFXRuntime.cvPixelBufferRetain(s.lastBuffer)
	}
	if pb == 0 {
		return
	}
	defer avExtrasRuntime.cvFree(pb)

	s.mu.Lock()
	s.forceRedraw = false
	s.mu.Unlock()

	layerBounds := avSend[nsRect](s.metalLayer, "bounds")
	dstW := uint64(math.Round(layerBounds.Size.Width * scale))
	dstH := uint64(math.Round(layerBounds.Size.Height * scale))
	if dstW < 2 || dstH < 2 {
		return
	}
	srcW := uint64(avExtrasRuntime.cvWidth(pb))
	srcH := uint64(avExtrasRuntime.cvHeight(pb))
	if srcW < 2 || srcH < 2 {
		return
	}

	var cvTex uintptr
	if ret := avMetalFXRuntime.cvMetalCacheCreateTex(
		0, s.textureCache, pb, 0, mtlPixelFormatBGRA8Unorm, uintptr(srcW), uintptr(srcH), 0, &cvTex,
	); ret != 0 || cvTex == 0 {
		return
	}
	defer func() {
		avMetalFXRuntime.cfRelease(cvTex)
		avMetalFXRuntime.cvMetalCacheFlush(s.textureCache, 0)
	}()

	inTex := avMetalFXRuntime.cvMetalTexGetTexture(cvTex)
	if inTex == 0 {
		return
	}

	avSend[struct{}](s.metalLayer, "setDrawableSize:", nsSize{Width: float64(dstW), Height: float64(dstH)})
	drawable := avSend[objc.ID](s.metalLayer, "nextDrawable")
	if drawable == 0 {
		return
	}
	outTex := avSend[objc.ID](drawable, "texture")
	cmdBuf := avSend[objc.ID](s.commandQueue, "commandBuffer")
	if outTex == 0 || cmdBuf == 0 {
		return
	}

	// Core Image 必须覆盖实际取得的 drawable。Retina 下逻辑尺寸和纹理像素可能相差一倍。
	dstW, dstH = avSend[uint64](outTex, "width"), avSend[uint64](outTex, "height")
	if dstW < 2 || dstH < 2 {
		return
	}
	s.encodeFrameLocked(cmdBuf, inTex, srcW, srcH, outTex, dstW, dstH, params)

	avSend[struct{}](cmdBuf, "presentDrawable:", drawable)
	avSend[struct{}](cmdBuf, "commit")

	if !s.hasDrawn {
		s.hasDrawn = true
		avSend[struct{}](s.metalLayer, "setHidden:", false)
	}
}

func (s *avMetalFXSession) encodeFrameLocked(
	cmdBuf objc.ID,
	inTex objc.ID, srcW, srcH uint64,
	outTex objc.ID, dstW, dstH uint64,
	params avMetalFXParams,
) {
	imgOpts := avSend[objc.ID](objc.ID(objc.GetClass("NSMutableDictionary")), "dictionaryWithCapacity:", 1)
	if avMetalFXRuntime.ciImageColorSpaceKey != 0 && s.renderColorSpace != 0 {
		avSend[struct{}](imgOpts, "setObject:forKey:", objc.ID(s.renderColorSpace), avMetalFXRuntime.ciImageColorSpaceKey)
	}

	// 1. 色彩微调阶段（仅在任一滑块非 0 时执行）。
	stageTex := inTex
	if params.brightness != 0 || params.contrast != 0 || params.saturation != 0 || params.gamma != 0 {
		if colorDst := s.ensureTempTexLocked(&s.colorTex, srcW, srcH); colorDst != 0 {
			img := avSend[objc.ID](objc.ID(objc.GetClass("CIImage")), "imageWithMTLTexture:options:", inTex, imgOpts)
			if img != 0 {
				if params.brightness != 0 || params.contrast != 0 || params.saturation != 0 {
					cc := avSend[objc.ID](objc.ID(objc.GetClass("CIFilter")), "filterWithName:", nsString("CIColorControls"))
					if cc != 0 {
						avSend[struct{}](cc, "setValue:forKey:", img, avMetalFXRuntime.ciInputImageKey)
						avSend[struct{}](cc, "setValue:forKey:", nsNumberDouble(float64(params.brightness)/200.0), avMetalFXRuntime.ciInputBrightnessKey)
						avSend[struct{}](cc, "setValue:forKey:", nsNumberDouble(1.0+float64(params.contrast)/100.0), avMetalFXRuntime.ciInputContrastKey)
						avSend[struct{}](cc, "setValue:forKey:", nsNumberDouble(1.0+float64(params.saturation)/100.0), avMetalFXRuntime.ciInputSaturationKey)
						if out := avSend[objc.ID](cc, "outputImage"); out != 0 {
							img = out
						}
					}
				}
				if params.gamma != 0 {
					gm := avSend[objc.ID](objc.ID(objc.GetClass("CIFilter")), "filterWithName:", nsString("CIGammaAdjust"))
					if gm != 0 {
						avSend[struct{}](gm, "setValue:forKey:", img, avMetalFXRuntime.ciInputImageKey)
						avSend[struct{}](gm, "setValue:forKey:", nsNumberDouble(math.Pow(2.0, -float64(params.gamma)/50.0)), nsString("inputPower"))
						if out := avSend[objc.ID](gm, "outputImage"); out != 0 {
							img = out
						}
					}
				}
				avSend[struct{}](
					s.ciContext,
					"render:toMTLTexture:commandBuffer:bounds:colorSpace:",
					img, colorDst, cmdBuf, nsRect{Size: nsSize{Width: float64(srcW), Height: float64(srcH)}}, s.renderColorSpace,
				)
				stageTex = colorDst
			}
		}
	}

	// 2. 按画面填充比例计算逻辑绘制尺寸。
	scaleX := float64(dstW) / float64(srcW)
	scaleY := float64(dstH) / float64(srcH)
	drawW, drawH := float64(dstW), float64(dstH)
	switch normalizeAspectMode(params.aspectMode) {
	case "auto":
		fit := math.Min(scaleX, scaleY)
		drawW, drawH = float64(srcW)*fit, float64(srcH)*fit
	case "fill":
		fill := math.Max(scaleX, scaleY)
		drawW, drawH = float64(srcW)*fill, float64(srcH)*fill
	}
	targetW := uint64(math.Max(2, math.Round(drawW)))
	targetH := uint64(math.Max(2, math.Round(drawH)))

	// 3. MetalFX 硬件空间超分（仅在开启超分且确实放大时激活）。
	finalSource := stageTex
	finalSrcW, finalSrcH := srcW, srcH
	if params.upscale && targetW > srcW && targetH > srcH {
		fxOutW := min(targetW, min(srcW*4, uint64(4096)))
		fxOutH := min(targetH, min(srcH*4, uint64(4096)))
		if fxOutW > srcW && fxOutH > srcH {
			upTex := s.ensureTempTexLocked(&s.upscaledTex, fxOutW, fxOutH)
			scaler := objc.ID(0)
			if upTex != 0 {
				scaler = s.ensureSpatialScalerLocked(srcW, srcH, fxOutW, fxOutH)
			}
			if scaler != 0 && upTex != 0 {
				avSend[struct{}](scaler, "setColorTexture:", stageTex)
				avSend[struct{}](scaler, "setOutputTexture:", upTex)
				avSend[struct{}](scaler, "setInputContentWidth:", srcW)
				avSend[struct{}](scaler, "setInputContentHeight:", srcH)
				avSend[struct{}](scaler, "encodeToCommandBuffer:", cmdBuf)
				finalSource = upTex
				finalSrcW, finalSrcH = fxOutW, fxOutH
			}
		}
	}

	// 4. 纯黑底图 + NSAffineTransform 居中缩放合成输出（零结构体 ABI 隐患）。
	blackColor := avSend[objc.ID](objc.ID(objc.GetClass("CIColor")), "colorWithRed:green:blue:alpha:", 0.0, 0.0, 0.0, 1.0)
	composed := avSend[objc.ID](objc.ID(objc.GetClass("CIImage")), "imageWithColor:", blackColor)

	if img := avSend[objc.ID](objc.ID(objc.GetClass("CIImage")), "imageWithMTLTexture:options:", finalSource, imgOpts); img != 0 {
		sx := drawW / float64(finalSrcW)
		sy := drawH / float64(finalSrcH)
		offX := (float64(dstW) - drawW) * 0.5
		offY := (float64(dstH) - drawH) * 0.5

		xf := avSend[objc.ID](objc.ID(objc.GetClass("NSAffineTransform")), "transform")
		if xf != 0 {
			// CVPixelBuffer (IOSurface) 经 MetalTexture 送入 CIContext 输出至 CAMetalLayer 时需垂直翻转对齐屏幕顶部。
			avSend[struct{}](xf, "translateXBy:yBy:", offX, drawH+offY)
			avSend[struct{}](xf, "scaleXBy:yBy:", sx, -sy)
			if af := avSend[objc.ID](objc.ID(objc.GetClass("CIFilter")), "filterWithName:", nsString("CIAffineTransform")); af != 0 {
				avSend[struct{}](af, "setValue:forKey:", img, avMetalFXRuntime.ciInputImageKey)
				avSend[struct{}](af, "setValue:forKey:", xf, nsString("inputTransform"))
				if out := avSend[objc.ID](af, "outputImage"); out != 0 {
					img = out
				}
			}
		}
		composed = avSend[objc.ID](img, "imageByCompositingOverImage:", composed)
	}

	if composed != 0 {
		fullRect := nsRect{Size: nsSize{Width: float64(dstW), Height: float64(dstH)}}
		avSend[struct{}](
			s.ciContext,
			"render:toMTLTexture:commandBuffer:bounds:colorSpace:",
			composed, outTex, cmdBuf, fullRect, s.renderColorSpace,
		)
	}
}

func (s *avMetalFXSession) updateLocked(params avMetalFXParams) {
	s.mu.Lock()
	transformChanged := s.params.rotateDeg != params.rotateDeg || s.params.mirror != params.mirror
	s.params = params
	s.forceRedraw = true
	s.mu.Unlock()
	if transformChanged {
		s.applyLayerTransformLocked(params)
	}
	s.tickMainLocked()
}

func (s *avMetalFXSession) destroyLocked() {
	if s.stopped.Swap(true) {
		return
	}
	close(s.stopCh)
	if s.metalLayer != 0 {
		avSend[struct{}](s.metalLayer, "removeFromSuperlayer")
		avSend[struct{}](s.metalLayer, "release")
		s.metalLayer = 0
	}
	if s.item != 0 && s.videoOutput != 0 {
		avSend[struct{}](s.item, "removeOutput:", s.videoOutput)
	}
	if s.videoOutput != 0 {
		avSend[struct{}](s.videoOutput, "release")
		s.videoOutput = 0
	}
	if s.spatialScaler != 0 {
		avSend[struct{}](s.spatialScaler, "release")
		s.spatialScaler = 0
	}
	if s.colorTex != 0 {
		avSend[struct{}](s.colorTex, "release")
		s.colorTex = 0
	}
	if s.upscaledTex != 0 {
		avSend[struct{}](s.upscaledTex, "release")
		s.upscaledTex = 0
	}
	if s.lastBuffer != 0 {
		avExtrasRuntime.cvFree(s.lastBuffer)
		s.lastBuffer = 0
	}
	if s.ciContext != 0 {
		avSend[struct{}](s.ciContext, "release")
		s.ciContext = 0
	}
	if s.textureCache != 0 {
		avMetalFXRuntime.cfRelease(s.textureCache)
		s.textureCache = 0
	}
	if s.renderColorSpace != 0 {
		avMetalFXRuntime.cgColorSpaceRelease(s.renderColorSpace)
		s.renderColorSpace = 0
	}
	if s.commandQueue != 0 {
		avSend[struct{}](s.commandQueue, "release")
		s.commandQueue = 0
	}
	if s.device != 0 {
		avSend[struct{}](s.device, "release")
		s.device = 0
	}
}

// syncMetalFXLocked 按需挂载/热更新/卸载 MetalFX 渲染层（须在主线程调用）。
func (p *darwinAVPlayer) syncMetalFXLocked() {
	if p.item == 0 || p.view == 0 || p.layer == 0 {
		return
	}
	params := avMetalFXParams{
		upscale:    p.metalFXUpscale,
		brightness: p.videoBrightness,
		contrast:   p.videoContrast,
		saturation: p.videoSaturation,
		gamma:      p.videoGamma,
		aspectMode: p.aspectMode,
		rotateDeg:  p.rotateDeg,
		mirror:     p.mirror,
	}
	if !params.active() {
		p.destroyMetalFXLocked()
		return
	}
	if p.metalFXSession == nil {
		p.metalFXSession = newAVMetalFXSessionLocked(p.item, p.view, p.layer, params)
		return
	}
	p.metalFXSession.updateLocked(params)
}

func (p *darwinAVPlayer) destroyMetalFXLocked() {
	if p.metalFXSession != nil {
		p.metalFXSession.destroyLocked()
		p.metalFXSession = nil
	}
}

// setVideoEnhancements 热更新 AVPlayer 的 MetalFX 空间超分与色彩微调参数。
func (p *darwinAVPlayer) setVideoEnhancements(upscale bool, brightness, contrast, saturation, gamma int) error {
	onAVMain(func() {
		if p.player == 0 {
			return
		}
		p.metalFXUpscale = upscale
		p.videoBrightness = clampInt(brightness, -50, 50)
		p.videoContrast = clampInt(contrast, -50, 50)
		p.videoSaturation = clampInt(saturation, -50, 50)
		p.videoGamma = clampInt(gamma, -50, 50)
		p.syncMetalFXLocked()
	})
	return nil
}
