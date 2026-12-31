//go:build darwin

package player

import (
	"errors"
	"fmt"
	"image"
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// macOS CoreGraphics / AppKit 基础结构体与常量。
type nsPoint struct {
	X float64
	Y float64
}

type nsSize struct {
	Width  float64
	Height float64
}

type nsRect struct {
	Origin nsPoint
	Size   nsSize
}

const (
	nsViewWidthSizable  uintptr = 1 << 1
	nsViewHeightSizable uintptr = 1 << 4
	nsWindowBelow       int64   = -1

	nsOpenGLPFAOpenGLProfile uint32 = 99
	nsOpenGLProfile32Core    uint32 = 0x3200
	nsOpenGLPFADoubleBuffer  uint32 = 5
	nsOpenGLPFAAccelerated   uint32 = 73
	nsOpenGLPFAColorSize     uint32 = 8
	nsOpenGLPFAColorFloat    uint32 = 58
	nsOpenGLPFAAlphaSize     uint32 = 11

	nsOpenGLCPSwapInterval int64  = 222
	glPackAlignment        uint32 = 0x0D05
	glRGBA                 uint32 = 0x1908
	glUnsignedByte         uint32 = 0x1401

	mpvRenderParamInvalid          int32 = 0
	mpvRenderParamAPIType          int32 = 1
	mpvRenderParamOpenGLInitParams int32 = 2
	mpvRenderParamOpenGLFBO        int32 = 3
	mpvRenderParamFlipY            int32 = 4
	mpvRenderParamBlockForTarget   int32 = 12
)

type mpvRenderParam struct {
	Type int32
	_    int32 // 64 位对齐填充
	Data unsafe.Pointer
}

type mpvOpenGLInitParams struct {
	GetProcAddress    uintptr
	GetProcAddressCtx unsafe.Pointer
}

type mpvOpenGLFBO struct {
	FBO            int32
	W              int32
	H              int32
	InternalFormat int32
}

var (
	darwinInitOnce sync.Once
	mainQueueOnce  sync.Once
	mainQueueErr   error
	darwinInitErr  error

	// 系统库句柄与符号
	openGLHandle     uintptr
	mainQueueAddr    uintptr
	dispatchSyncF    func(queue uintptr, ctx unsafe.Pointer, work uintptr)
	cglLockContext   func(ctx uintptr) int32
	cglUnlockCtx     func(ctx uintptr) int32
	cglSetCurrentCtx func(ctx uintptr) int32
	cglFlushDrawable func(ctx uintptr) int32
	glPixelStorei    func(pname uint32, param int32)
	glReadPixels     func(x, y, width, height int32, format, typ uint32, pixels unsafe.Pointer)

	// Objective-C 类与选择器
	videoGLViewClass objc.Class
	selAlloc         objc.SEL
	selRetain        objc.SEL
	selRelease       objc.SEL
	selSuperview     objc.SEL
	selContentView   objc.SEL
	selBounds        objc.SEL
	selInitWithAttrs objc.SEL
	selInitFramePF   objc.SEL
	selSetAutoResize objc.SEL
	selSetBestRes    objc.SEL
	selSetWantsLayer objc.SEL
	selAddSubviewPos objc.SEL
	selRemoveSuper   objc.SEL
	selOpenGLContext objc.SEL
	selMakeCurrent   objc.SEL
	selSetValues     objc.SEL
	selCGLContextObj objc.SEL
	selConvertBack   objc.SEL
	selIsMainThread  objc.SEL

	// 全局回调与活动视图表
	glProcCallback   uintptr
	mpvUpdateCbPtr   uintptr
	mainSyncTramp    uintptr
	mainDispatchMu   sync.Mutex
	mainTaskMu       sync.Mutex
	mainTaskFn       func()
	surfaceMu        sync.RWMutex
	activeSurfaces   = map[uintptr]*embeddedSurface{}
	viewToSurface    = map[objc.ID]*embeddedSurface{}
	surfaceIDCounter atomic.Uintptr
)

type captureResult struct {
	img *image.RGBA
	err error
}

type embeddedSurface struct {
	id             uintptr
	glView         objc.ID
	cglCtx         uintptr
	renderCtx      uintptr
	setUpdateCbFn  func(ctx uintptr, cb uintptr, cbCtx uintptr)
	renderFn       func(ctx uintptr, params *mpvRenderParam) int32
	freeFn         func(ctx uintptr)
	backingW       atomic.Int32
	backingH       atomic.Int32
	inLiveResize   atomic.Bool
	suspendUntilMs atomic.Int64
	renderCh       chan struct{}
	captureCh      chan chan captureResult
	stopCh         chan struct{}
	loopDone       chan struct{}
	tornDown       atomic.Bool
	canEDR         bool
	edrRequested   bool // 只由事件循环通过 AppKit 主线程修改。
	edrConfig      atomic.Pointer[edrTarget]
	displayedRange atomic.Uint32 // 最近一次成功提交到 AppKit 的视频动态范围。
	edrFailed      atomic.Bool
	edrBuffer      *edrFramebuffer // OpenGL 渲染线程持有，退出后归 Detach 清理。
}

// initDarwinMainQueue 为各个 macOS 视频层提供共享的 AppKit 主线程入口。
func initDarwinMainQueue() error {
	mainQueueOnce.Do(func() {
		sysLib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			mainQueueErr = fmt.Errorf("加载 libSystem 失败：%w", err)
			return
		}
		mainQueueAddr, err = purego.Dlsym(sysLib, "_dispatch_main_q")
		if err != nil {
			mainQueueErr = fmt.Errorf("查找 _dispatch_main_q 失败：%w", err)
			return
		}
		purego.RegisterLibFunc(&dispatchSyncF, sysLib, "dispatch_sync_f")
		selIsMainThread = objc.RegisterName("isMainThread")
		mainSyncTramp = purego.NewCallback(func(_ uintptr) uintptr {
			mainTaskMu.Lock()
			fn := mainTaskFn
			mainTaskFn = nil
			mainTaskMu.Unlock()
			if fn != nil {
				fn()
			}
			return 0
		})
	})
	return mainQueueErr
}

// initDarwinRuntime 加载 libmpv 所使用的 OpenGL 渲染环境。
func initDarwinRuntime() error {
	darwinInitOnce.Do(func() {
		if err := initDarwinMainQueue(); err != nil {
			darwinInitErr = err
			return
		}
		glLib, err := purego.Dlopen("/System/Library/Frameworks/OpenGL.framework/OpenGL", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			darwinInitErr = fmt.Errorf("加载 OpenGL.framework 失败：%w", err)
			return
		}
		openGLHandle = glLib
		purego.RegisterLibFunc(&cglLockContext, glLib, "CGLLockContext")
		purego.RegisterLibFunc(&cglUnlockCtx, glLib, "CGLUnlockContext")
		purego.RegisterLibFunc(&cglSetCurrentCtx, glLib, "CGLSetCurrentContext")
		purego.RegisterLibFunc(&cglFlushDrawable, glLib, "CGLFlushDrawable")
		purego.RegisterLibFunc(&glPixelStorei, glLib, "glPixelStorei")
		purego.RegisterLibFunc(&glReadPixels, glLib, "glReadPixels")
		initDarwinEDR(glLib)

		_, _ = purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)

		selAlloc = objc.RegisterName("alloc")
		selRetain = objc.RegisterName("retain")
		selRelease = objc.RegisterName("release")
		selSuperview = objc.RegisterName("superview")
		selContentView = objc.RegisterName("contentView")
		selBounds = objc.RegisterName("bounds")
		selInitWithAttrs = objc.RegisterName("initWithAttributes:")
		selInitFramePF = objc.RegisterName("initWithFrame:pixelFormat:")
		selSetAutoResize = objc.RegisterName("setAutoresizingMask:")
		selSetBestRes = objc.RegisterName("setWantsBestResolutionOpenGLSurface:")
		selSetWantsLayer = objc.RegisterName("setWantsLayer:")
		selAddSubviewPos = objc.RegisterName("addSubview:positioned:relativeTo:")
		selRemoveSuper = objc.RegisterName("removeFromSuperview")
		selOpenGLContext = objc.RegisterName("openGLContext")
		selMakeCurrent = objc.RegisterName("makeCurrentContext")
		selSetValues = objc.RegisterName("setValues:forParameter:")
		selCGLContextObj = objc.RegisterName("CGLContextObj")
		selConvertBack = objc.RegisterName("convertRectToBacking:")

		glProcCallback = purego.NewCallback(func(_ uintptr, namePtr *byte) uintptr {
			name := goStringFromPtr(namePtr)
			if name == "" || openGLHandle == 0 {
				return 0
			}
			sym, err := purego.Dlsym(openGLHandle, name)
			if err != nil {
				return 0
			}
			return sym
		})

		// 非阻塞帧合并通知：直接唤醒后台独立渲染线程，绝不占用 AppKit 主线程！
		mpvUpdateCbPtr = purego.NewCallback(func(surfID uintptr) uintptr {
			surfaceMu.RLock()
			s := activeSurfaces[surfID]
			surfaceMu.RUnlock()
			if s != nil {
				s.signalRender()
			}
			return 0
		})

		superCls := objc.GetClass("NSOpenGLView")
		if superCls == 0 {
			darwinInitErr = fmt.Errorf("未找到 NSOpenGLView 类")
			return
		}
		cls, err := objc.RegisterClass(
			"AniKinoVideoGLView",
			superCls,
			nil,
			nil,
			[]objc.MethodDef{
				{
					Cmd: objc.RegisterName("isOpaque"),
					Fn: func(self objc.ID, _ objc.SEL) bool {
						return true
					},
				},
				{
					Cmd: objc.RegisterName("hitTest:"),
					Fn: func(self objc.ID, _ objc.SEL, _ nsPoint) objc.ID {
						// 鼠标事件全部穿透给上层透明 WKWebView（Vue 播放页）
						return 0
					},
				},
				{
					Cmd: objc.RegisterName("viewWillStartLiveResize"),
					Fn: func(self objc.ID, cmd objc.SEL) {
						objc.SendSuper[uintptr](self, cmd)
						surfaceMu.RLock()
						s := viewToSurface[self]
						surfaceMu.RUnlock()
						if s != nil {
							s.inLiveResize.Store(true)
							s.signalRender()
						}
					},
				},
				{
					Cmd: objc.RegisterName("viewDidEndLiveResize"),
					Fn: func(self objc.ID, cmd objc.SEL) {
						objc.SendSuper[uintptr](self, cmd)
						surfaceMu.RLock()
						s := viewToSurface[self]
						surfaceMu.RUnlock()
						if s != nil {
							s.inLiveResize.Store(false)
							s.updateBackingSizeOnMain()
							s.signalRender()
						}
					},
				},
				{
					Cmd: objc.RegisterName("reshape"),
					Fn: func(self objc.ID, cmd objc.SEL) {
						objc.SendSuper[uintptr](self, cmd)
						surfaceMu.RLock()
						s := viewToSurface[self]
						surfaceMu.RUnlock()
						if s != nil {
							s.updateBackingSizeOnMain()
							// AppKit 只发布最新尺寸，后台渲染线程负责合并拖动期间的请求。
							s.signalRender()
						}
					},
				},
				{
					Cmd: objc.RegisterName("drawRect:"),
					Fn: func(self objc.ID, _ objc.SEL, _ nsRect) {
						surfaceMu.RLock()
						s := viewToSurface[self]
						surfaceMu.RUnlock()
						if s != nil && !s.isSuspended() {
							s.signalRender()
						}
					},
				},
			},
		)
		if err != nil {
			cls = objc.GetClass("AniKinoVideoGLView")
			if cls == 0 {
				darwinInitErr = fmt.Errorf("注册 AniKinoVideoGLView 失败：%w", err)
				return
			}
		}
		videoGLViewClass = cls
	})
	return darwinInitErr
}

func runOnMainSync(fn func()) {
	nsThread := objc.ID(objc.GetClass("NSThread"))
	if objc.Send[bool](nsThread, selIsMainThread) {
		fn()
		return
	}
	// 保证并发提交的同步任务不会覆盖正在等待主线程取走的闭包。
	mainDispatchMu.Lock()
	defer mainDispatchMu.Unlock()
	mainTaskMu.Lock()
	mainTaskFn = fn
	mainTaskMu.Unlock()
	dispatchSyncF(mainQueueAddr, nil, mainSyncTramp)
}

func preparePlatformForMPVCreate() {}

func prepareEmbeddedSurface(_ uintptr) (int64, *embeddedSurface, error) {
	return 0, nil, nil
}

func attachEmbeddedSurface(windowHandle uintptr, lib uintptr, mpvCtx uintptr) (*embeddedSurface, error) {
	if windowHandle == 0 || mpvCtx == 0 {
		return nil, fmt.Errorf("无效的窗口或 libmpv 句柄")
	}
	if err := initDarwinRuntime(); err != nil {
		return nil, err
	}

	var createFn func(res *uintptr, mpv uintptr, params *mpvRenderParam) int32
	var setUpdateCbFn func(ctx uintptr, cb uintptr, cbCtx uintptr)
	var renderFn func(ctx uintptr, params *mpvRenderParam) int32
	var freeFn func(ctx uintptr)

	// 渲染器复用播放内核的库引用，缺少平台所需导出时由播放流程处理错误。
	if err := bindLibmpvSymbols(lib,
		libmpvSymbol{"mpv_render_context_create", &createFn},
		libmpvSymbol{"mpv_render_context_set_update_callback", &setUpdateCbFn},
		libmpvSymbol{"mpv_render_context_render", &renderFn},
		libmpvSymbol{"mpv_render_context_free", &freeFn},
	); err != nil {
		return nil, fmt.Errorf("加载 libmpv render API 失败：%w", err)
	}

	var surface *embeddedSurface
	var setupErr error

	runOnMainSync(func() {
		win := objc.ID(windowHandle)
		content := objc.Send[objc.ID](win, selContentView)
		if content == 0 {
			setupErr = fmt.Errorf("无法获取主窗口 contentView")
			return
		}
		bounds := objc.Send[nsRect](content, selBounds)

		attrs := []uint32{
			nsOpenGLPFAOpenGLProfile, nsOpenGLProfile32Core,
			nsOpenGLPFADoubleBuffer,
			nsOpenGLPFAAccelerated,
			nsOpenGLPFAColorSize, 24,
			nsOpenGLPFAAlphaSize, 8,
			0,
		}
		pfCls := objc.ID(objc.GetClass("NSOpenGLPixelFormat"))
		floatAttrs := []uint32{
			nsOpenGLPFAOpenGLProfile, nsOpenGLProfile32Core,
			nsOpenGLPFADoubleBuffer, nsOpenGLPFAAccelerated,
			nsOpenGLPFAColorSize, 64, nsOpenGLPFAColorFloat, 0,
		}
		pf := objc.Send[objc.ID](objc.Send[objc.ID](pfCls, selAlloc), selInitWithAttrs, &floatAttrs[0])
		floatFormat := pf != 0
		if !floatFormat {
			pf = objc.Send[objc.ID](objc.Send[objc.ID](pfCls, selAlloc), selInitWithAttrs, &attrs[0])
		}
		if pf == 0 {
			setupErr = fmt.Errorf("创建 NSOpenGLPixelFormat 失败")
			return
		}

		glView := objc.Send[objc.ID](
			objc.Send[objc.ID](objc.ID(videoGLViewClass), selAlloc),
			selInitFramePF,
			bounds,
			pf,
		)
		objc.Send[uintptr](pf, selRelease)
		if glView == 0 {
			setupErr = fmt.Errorf("创建 AniKinoVideoGLView 失败")
			return
		}

		objc.Send[uintptr](glView, selSetAutoResize, nsViewWidthSizable|nsViewHeightSizable)
		objc.Send[uintptr](glView, selSetBestRes, true)
		objc.Send[uintptr](glView, selSetWantsLayer, true)

		// 挂载到 contentView 最底层（透明 WKWebView 正下方）
		objc.Send[uintptr](content, selAddSubviewPos, glView, nsWindowBelow, objc.ID(0))

		glCtx := objc.Send[objc.ID](glView, selOpenGLContext)
		objc.Send[uintptr](glCtx, selMakeCurrent)
		var componentType int32
		if floatFormat {
			glGetFramebufferAtt(glFramebuffer, 0x0402 /* GL_BACK_LEFT */, 0x8211 /* GL_FRAMEBUFFER_ATTACHMENT_COMPONENT_TYPE */, &componentType)
		}
		// 关闭阻塞式 VSync 等待：mpv 已有精确帧时钟，避免 cglFlushDrawable 持锁阻塞 AppKit 全屏/缩放动画
		swapInt := int32(0)
		objc.Send[uintptr](glCtx, selSetValues, &swapInt, nsOpenGLCPSwapInterval)
		cgl := objc.Send[uintptr](glCtx, selCGLContextObj)

		apiTypeBytes := []byte("opengl\x00")
		glInit := mpvOpenGLInitParams{
			GetProcAddress:    glProcCallback,
			GetProcAddressCtx: nil,
		}
		params := []mpvRenderParam{
			{Type: mpvRenderParamAPIType, Data: unsafe.Pointer(&apiTypeBytes[0])},
			{Type: mpvRenderParamOpenGLInitParams, Data: unsafe.Pointer(&glInit)},
			{Type: mpvRenderParamInvalid, Data: nil},
		}

		var rctx uintptr
		if rc := createFn(&rctx, mpvCtx, &params[0]); rc < 0 || rctx == 0 {
			objc.Send[uintptr](glView, selRemoveSuper)
			objc.Send[uintptr](glView, selRelease)
			setupErr = fmt.Errorf("创建 libmpv OpenGL 渲染上下文失败（错误码 %d）", rc)
			return
		}
		// 解绑主线程的 GL 上下文，交由专属后台渲染线程接管
		cglSetCurrentCtx(0)

		id := surfaceIDCounter.Add(1)
		s := &embeddedSurface{
			id:            id,
			glView:        glView,
			cglCtx:        cgl,
			renderCtx:     rctx,
			setUpdateCbFn: setUpdateCbFn,
			renderFn:      renderFn,
			freeFn:        freeFn,
			renderCh:      make(chan struct{}, 1),
			captureCh:     make(chan chan captureResult, 1),
			stopCh:        make(chan struct{}),
			loopDone:      make(chan struct{}),
			canEDR:        componentType == glFloat && objc.Send[bool](glView, selRespondsTo, selSetOpenGLEDR),
		}
		s.updateBackingSizeOnMain()

		// 显式 retain 防止窗口关闭时被 superview 提前释放
		objc.Send[objc.ID](glView, selRetain)
		surfaceMu.Lock()
		activeSurfaces[id] = s
		viewToSurface[glView] = s
		surfaceMu.Unlock()

		go s.renderLoop()
		setUpdateCbFn(rctx, mpvUpdateCbPtr, id)
		surface = s
	})

	if setupErr != nil {
		return nil, setupErr
	}
	return surface, nil
}

func (s *embeddedSurface) updateBackingSizeOnMain() {
	if s == nil || s.glView == 0 {
		return
	}
	bounds := objc.Send[nsRect](s.glView, selBounds)
	backing := objc.Send[nsRect](s.glView, selConvertBack, bounds)
	s.backingW.Store(int32(backing.Size.Width))
	s.backingH.Store(int32(backing.Size.Height))
}

// isSuspended 只在显式窗口过渡期间暂停，用户拖动边框不能阻断视频帧。
func (s *embeddedSurface) isSuspended() bool {
	if s == nil {
		return true
	}
	until := s.suspendUntilMs.Load()
	return until > 0 && time.Now().UnixMilli() < until
}

// BeginTransition 在全屏/缩小过渡动画期间暂停后台 OpenGL 渲染，防止与 AppKit 抢锁卡顿，并在 maxDur 后兜底自动恢复。
func (s *embeddedSurface) BeginTransition(maxDur time.Duration) {
	if s == nil || s.tornDown.Load() {
		return
	}
	until := time.Now().Add(maxDur).UnixMilli()
	s.suspendUntilMs.Store(until)
	go func(expected int64) {
		time.Sleep(maxDur + 30*time.Millisecond)
		if s.suspendUntilMs.CompareAndSwap(expected, 0) {
			s.signalRender()
		}
	}(until)
}

// EndTransition 全屏过渡动画结束瞬间立即恢复高清帧渲染。
func (s *embeddedSurface) EndTransition() {
	if s == nil || s.tornDown.Load() {
		return
	}
	s.suspendUntilMs.Store(0)
	s.signalRender()
}

func (s *embeddedSurface) signalRender() {
	if s == nil || s.tornDown.Load() || s.isSuspended() {
		return
	}
	select {
	case s.renderCh <- struct{}{}:
	default:
		// 已有待渲染帧信号时自动合并，避免堆积
	}
}

// CaptureFrame 在独立 OpenGL 渲染线程抓取当前完整渲染帧（包含 Anime4K 超分、HDR 色调映射与字幕），
// 避免精简版 libmpv 缺失 libavcodec 图像编码器导致 screenshot-to-file 返回错误码 -12。
func (s *embeddedSurface) CaptureFrame() (*image.RGBA, error) {
	if s == nil || s.tornDown.Load() || s.renderCtx == 0 || s.cglCtx == 0 {
		return nil, errors.New("当前渲染表面不可用")
	}
	reply := make(chan captureResult, 1)
	select {
	case s.captureCh <- reply:
	case <-s.stopCh:
		return nil, errors.New("播放器已停止")
	case <-time.After(3 * time.Second):
		return nil, errors.New("等待渲染帧超时")
	}
	select {
	case res := <-reply:
		return res.img, res.err
	case <-s.stopCh:
		return nil, errors.New("播放器已停止")
	case <-time.After(3 * time.Second):
		return nil, errors.New("读取渲染帧超时")
	}
}

// renderLoop 在独立锁定 OS 线程执行全部 OpenGL 渲染与交换，完全不阻塞 macOS 主线程与 Vue UI 交互。
func (s *embeddedSurface) renderLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(s.loopDone)

	// 等待期间不持有 CGL 锁。容量为 1 的 renderCh 合并尺寸更新和 mpv 的帧通知。
	var lastDraw time.Time
	for {
		select {
		case <-s.stopCh:
			cglSetCurrentCtx(0)
			return
		case reply := <-s.captureCh:
			if s.tornDown.Load() || s.renderCtx == 0 || s.cglCtx == 0 {
				reply <- captureResult{err: errors.New("当前渲染表面不可用")}
				continue
			}
			w := int(s.backingW.Load())
			h := int(s.backingH.Load())
			if w <= 0 || h <= 0 {
				reply <- captureResult{err: errors.New("视频画面尚未就绪")}
				continue
			}

			cglLockContext(s.cglCtx)
			cglSetCurrentCtx(s.cglCtx)
			target, ok := s.renderFrame(int32(w), int32(h))
			if !ok {
				cglUnlockCtx(s.cglCtx)
				reply <- captureResult{err: errors.New("当前视频帧无法截图")}
				continue
			}
			var raw []byte
			var linear []float32
			glPixelStorei(glPackAlignment, 1)
			if target != nil {
				linear = make([]float32, w*h*4)
				glReadPixels(0, 0, int32(w), int32(h), glRGBA, glFloat, unsafe.Pointer(&linear[0]))
			} else {
				raw = make([]byte, w*h*4)
				glReadPixels(0, 0, int32(w), int32(h), glRGBA, glUnsignedByte, unsafe.Pointer(&raw[0]))
			}
			s.presentRenderFrame(target)
			cglUnlockCtx(s.cglCtx)
			if target != nil {
				raw = edrScreenshotSRGB(linear, target.primaries == "display-p3")
			}

			// OpenGL 帧缓冲原点在左下角，按行上下翻转为标准顶到底 RGBA，并强制不透明 Alpha=255
			img := image.NewRGBA(image.Rect(0, 0, w, h))
			stride := w * 4
			for y := 0; y < h; y++ {
				srcRow := raw[(h-1-y)*stride : (h-y)*stride]
				dstRow := img.Pix[y*stride : (y+1)*stride]
				copy(dstRow, srcRow)
				for x := 3; x < stride; x += 4 {
					dstRow[x] = 255
				}
			}
			reply <- captureResult{img: img}
		case <-s.renderCh:
			if s.inLiveResize.Load() {
				// 拖动时最多 30 帧/秒，限制高频 reshape 触发的纹理重分配。
				if delay := time.Second/30 - time.Since(lastDraw); delay > 0 {
					select {
					case <-time.After(delay):
					case <-s.stopCh:
						cglSetCurrentCtx(0)
						return
					}
				}
			}
			if s.tornDown.Load() || s.isSuspended() || s.renderCtx == 0 || s.cglCtx == 0 {
				continue
			}
			w := s.backingW.Load()
			h := s.backingH.Load()
			if w <= 0 || h <= 0 {
				continue
			}

			cglLockContext(s.cglCtx)
			cglSetCurrentCtx(s.cglCtx)

			lastDraw = time.Now()
			if target, ok := s.renderFrame(w, h); ok {
				s.presentRenderFrame(target)
			}
			cglUnlockCtx(s.cglCtx)
		}
	}
}

// presentRenderFrame 只在系统成功提交帧后更新显示范围，供实时统计读取。
func (s *embeddedSurface) presentRenderFrame(target *edrTarget) {
	if cglFlushDrawable(s.cglCtx) != 0 {
		return
	}
	if target == nil {
		s.displayedRange.Store(mpvDisplaySDR)
	} else {
		s.displayedRange.Store(mpvDisplayEDR)
	}
}

// renderFrame 在当前 GL 上下文中绘制。HDR 先写入浮点中间缓冲，再按 EDR 尺度呈现。
func (s *embeddedSurface) renderFrame(w, h int32) (*edrTarget, bool) {
	target := s.edrConfig.Load()
	fbo := mpvOpenGLFBO{W: w, H: h}
	if s.canEDR {
		fbo.InternalFormat = glRGBA16F
	}
	if target != nil {
		if s.edrBuffer == nil && !s.edrFailed.Load() {
			s.edrBuffer = newEDRFramebuffer()
		}
		if s.edrBuffer == nil || !s.edrBuffer.resize(w, h) {
			s.failEDRFrame()
			s.displayedRange.Store(mpvDisplayUnknown)
			return nil, false
		}
		fbo.FBO = int32(s.edrBuffer.framebuffer)
	}

	flipY := int32(1)
	// 交互缩放时不在 CGL 锁内等待下一帧的目标时间，正常播放仍按 mpv 时钟同步。
	blockForTarget := int32(1)
	if s.inLiveResize.Load() {
		blockForTarget = 0
	}
	params := []mpvRenderParam{
		{Type: mpvRenderParamOpenGLFBO, Data: unsafe.Pointer(&fbo)},
		{Type: mpvRenderParamFlipY, Data: unsafe.Pointer(&flipY)},
		{Type: mpvRenderParamBlockForTarget, Data: unsafe.Pointer(&blockForTarget)},
		{Type: mpvRenderParamInvalid, Data: nil},
	}
	if s.renderFn(s.renderCtx, &params[0]) < 0 {
		s.displayedRange.Store(mpvDisplayUnknown)
		if target != nil {
			s.failEDRFrame()
		}
		glBindFramebuffer(glFramebuffer, 0)
		return nil, false
	}
	if target != nil {
		firstFrame := s.displayedRange.Load() != mpvDisplayEDR
		if firstFrame {
			_ = glGetEDRError()
		}
		s.edrBuffer.present(*target)
		if firstFrame && glGetEDRError() != 0 {
			s.failEDRFrame()
			return nil, false
		}
	}
	glBindFramebuffer(glFramebuffer, 0)
	return target, true
}

// 浮点渲染失败后让事件循环回到兼容的 SDR 目标，避免反复提交无效画面。
func (s *embeddedSurface) failEDRFrame() {
	if !s.edrFailed.Swap(true) {
		log.Print("[AniKino][Player] macOS 浮点视频帧无法呈现，恢复 SDR 色调映射")
	}
	s.displayedRange.Store(mpvDisplayUnknown)
}

func (s *embeddedSurface) Detach() {
	if s == nil || !s.tornDown.CompareAndSwap(false, true) {
		return
	}
	surfaceMu.Lock()
	delete(activeSurfaces, s.id)
	delete(viewToSurface, s.glView)
	surfaceMu.Unlock()

	if s.renderCtx != 0 && s.setUpdateCbFn != nil {
		s.setUpdateCbFn(s.renderCtx, 0, 0)
	}

	// 先停止后台渲染线程并等待其完全退出，再释放 renderCtx 与 GLView
	close(s.stopCh)
	<-s.loopDone

	runOnMainSync(func() {
		if s.renderCtx != 0 && s.freeFn != nil {
			if s.cglCtx != 0 {
				cglLockContext(s.cglCtx)
				cglSetCurrentCtx(s.cglCtx)
				s.edrBuffer.free()
				s.freeFn(s.renderCtx)
				cglSetCurrentCtx(0)
				cglUnlockCtx(s.cglCtx)
			} else {
				s.freeFn(s.renderCtx)
			}
			s.renderCtx = 0
		}
		if s.glView != 0 {
			if objc.Send[objc.ID](s.glView, selSuperview) != 0 {
				objc.Send[uintptr](s.glView, selRemoveSuper)
			}
			objc.Send[uintptr](s.glView, selRelease)
			objc.Send[uintptr](s.glView, selRelease)
			s.glView = 0
		}
	})
}
