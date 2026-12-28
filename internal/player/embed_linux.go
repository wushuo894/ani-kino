//go:build linux

package player

import (
	"fmt"
	"image"
	"math"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Linux 原生单窗口视频渲染层（零 cgo，纯 Go purego 调用 GTK3 GtkOverlay + GtkGLArea，同时兼容 X11 与 Wayland）。
const (
	linuxGLFBOBinding             uint32 = 0x8CA6
	linuxGLColorBuffer            uint32 = 0x4000
	linuxGLScissorBox             uint32 = 0x0C10
	linuxGLScissorTest            uint32 = 0x0C11
	linuxGLClearColor             uint32 = 0x0C22
	linuxGLColorWriteMask         uint32 = 0x0C23
	linuxGDKMaximized             uint32 = 1 << 2
	linuxGDKFullscreen            uint32 = 1 << 4
	linuxMPVParamInvalid          int32  = 0
	linuxMPVParamAPI              int32  = 1
	linuxMPVParamGLInit           int32  = 2
	linuxMPVParamGLFBO            int32  = 3
	linuxMPVParamFlipY            int32  = 4
	linuxMPVParamBlockForTarget   int32  = 12
	linuxMPVRenderUpdateFrameFlag uint64 = 1
)

type linuxMPVRenderParam struct {
	Type int32
	_    int32
	Data unsafe.Pointer
}

type linuxMPVGLInitParams struct {
	GetProcAddress    uintptr
	GetProcAddressCtx unsafe.Pointer
}

type linuxMPVGLFBO struct {
	FBO            int32
	W              int32
	H              int32
	InternalFormat int32
}

var (
	linuxInitOnce sync.Once
	linuxInitErr  error

	// GTK3 / GLib / GObject / OpenGL 动态符号
	gIdleAdd                func(fn uintptr, data uintptr) uint32
	gObjectRef              func(obj uintptr) uintptr
	gObjectUnref            func(obj uintptr)
	gSignalConnectData      func(instance uintptr, signal *byte, handler uintptr, data uintptr, destroy uintptr, flags uint32) uint64
	gSignalHandlerDisconn   func(instance uintptr, handlerID uint64)
	gtkBinGetChild          func(bin uintptr) uintptr
	gtkContainerRemove      func(container, widget uintptr)
	gtkContainerAdd         func(container, widget uintptr)
	gtkOverlayNew           func() uintptr
	gtkOverlayAddOverlay    func(overlay, widget uintptr)
	gtkOverlaySetPassThru   func(overlay, widget uintptr, pass bool)
	gtkGLAreaNew            func() uintptr
	gtkGLAreaSetHasAlpha    func(area uintptr, hasAlpha bool)
	gtkGLAreaAttachBuffers  func(area uintptr)
	gtkGLAreaSetAutoRender  func(area uintptr, auto bool)
	gtkGLAreaQueueRender    func(area uintptr)
	gtkGLAreaMakeCurrent    func(area uintptr)
	gtkWidgetShowAll        func(widget uintptr)
	gtkWidgetSetHexpand     func(widget uintptr, expand bool)
	gtkWidgetSetVexpand     func(widget uintptr, expand bool)
	gtkWidgetGetAllocWidth  func(widget uintptr) int32
	gtkWidgetGetAllocHeight func(widget uintptr) int32
	gtkWidgetGetScaleFactor func(widget uintptr) int32
	gtkWidgetGetWindow      func(widget uintptr) uintptr
	gdkWindowGetState       func(window uintptr) uint32
	linuxGlGetIntegerv      func(pname uint32, data *int32)
	linuxGlGetFloatv        func(pname uint32, data *float32)
	linuxGlGetBooleanv      func(pname uint32, data *uint8)
	linuxGlIsEnabled        func(cap uint32) uint8
	linuxGlEnable           func(cap uint32)
	linuxGlDisable          func(cap uint32)
	linuxGlScissor          func(x, y, w, h int32)
	linuxGlClearColor       func(r, g, b, a float32)
	linuxGlColorMask        func(r, g, b, a uint8)
	linuxGlClear            func(mask uint32)
	eglGetProcAddress       func(name *byte) uintptr
	glxGetProcAddressARB    func(name *byte) uintptr
	linuxGLHandle           uintptr

	linuxGLProcCb    uintptr
	linuxMPVUpdateCb uintptr
	linuxRenderSigCb uintptr
	linuxIdleTrampCb uintptr
	linuxQueueIdleCb uintptr
	linuxMainMu      sync.Mutex
	linuxMainTask    func()
	linuxMainDoneCh  chan struct{}
	linuxSurfMu      sync.RWMutex
	linuxSurfaces    = map[uintptr]*embeddedSurface{}
	linuxSurfIDGen   atomic.Uintptr
)

type embeddedSurface struct {
	id             uintptr
	win            uintptr
	origChild      uintptr
	overlay        uintptr
	glArea         uintptr
	renderSigID    uint64
	renderCtx      uintptr
	mpvCtx         uintptr
	createFn       func(res *uintptr, mpv uintptr, params *linuxMPVRenderParam) int32
	setUpdateCbFn  func(ctx uintptr, cb uintptr, cbCtx uintptr)
	updateFn       func(ctx uintptr) uint64
	renderFn       func(ctx uintptr, params *linuxMPVRenderParam) int32
	reportSwapFn   func(ctx uintptr)
	freeFn         func(ctx uintptr)
	pendingRender  atomic.Bool
	forceRender    atomic.Bool // 窗口状态改变后，即使没有新视频帧也要重新绘制。
	suspendUntilMs atomic.Int64
	tornDown       atomic.Bool
}

func initLinuxGTKRuntime() error {
	linuxInitOnce.Do(func() {
		glibLib, err := purego.Dlopen("libglib-2.0.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			linuxInitErr = fmt.Errorf("加载 libglib-2.0.so.0 失败：%w", err)
			return
		}
		gobjLib, err := purego.Dlopen("libgobject-2.0.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			linuxInitErr = fmt.Errorf("加载 libgobject-2.0.so.0 失败：%w", err)
			return
		}
		gtkLib, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			linuxInitErr = fmt.Errorf("加载 libgtk-3.so.0 失败：%w", err)
			return
		}

		// 同时兼容 Wayland (EGL) 与 X11 (GLX)
		if eglLib, eErr := purego.Dlopen("libEGL.so.1", purego.RTLD_NOW|purego.RTLD_GLOBAL); eErr == nil {
			if _, symErr := purego.Dlsym(eglLib, "eglGetProcAddress"); symErr == nil {
				purego.RegisterLibFunc(&eglGetProcAddress, eglLib, "eglGetProcAddress")
			}
		}
		if glLib, gErr := purego.Dlopen("libGL.so.1", purego.RTLD_NOW|purego.RTLD_GLOBAL); gErr == nil {
			linuxGLHandle = glLib
			if _, symErr := purego.Dlsym(glLib, "glXGetProcAddressARB"); symErr == nil {
				purego.RegisterLibFunc(&glxGetProcAddressARB, glLib, "glXGetProcAddressARB")
			}
		} else if glesLib, gErr2 := purego.Dlopen("libGLESv2.so.2", purego.RTLD_NOW|purego.RTLD_GLOBAL); gErr2 == nil {
			linuxGLHandle = glesLib
		} else {
			linuxInitErr = fmt.Errorf("未找到系统 OpenGL/GLES 运行库（libGL.so.1 / libGLESv2.so.2）")
			return
		}
		purego.RegisterLibFunc(&linuxGlGetIntegerv, linuxGLHandle, "glGetIntegerv")
		purego.RegisterLibFunc(&linuxGlGetFloatv, linuxGLHandle, "glGetFloatv")
		purego.RegisterLibFunc(&linuxGlGetBooleanv, linuxGLHandle, "glGetBooleanv")
		purego.RegisterLibFunc(&linuxGlIsEnabled, linuxGLHandle, "glIsEnabled")
		purego.RegisterLibFunc(&linuxGlEnable, linuxGLHandle, "glEnable")
		purego.RegisterLibFunc(&linuxGlDisable, linuxGLHandle, "glDisable")
		purego.RegisterLibFunc(&linuxGlScissor, linuxGLHandle, "glScissor")
		purego.RegisterLibFunc(&linuxGlClearColor, linuxGLHandle, "glClearColor")
		purego.RegisterLibFunc(&linuxGlColorMask, linuxGLHandle, "glColorMask")
		purego.RegisterLibFunc(&linuxGlClear, linuxGLHandle, "glClear")

		purego.RegisterLibFunc(&gIdleAdd, glibLib, "g_idle_add")
		purego.RegisterLibFunc(&gObjectRef, gobjLib, "g_object_ref")
		purego.RegisterLibFunc(&gObjectUnref, gobjLib, "g_object_unref")
		purego.RegisterLibFunc(&gSignalConnectData, gobjLib, "g_signal_connect_data")
		purego.RegisterLibFunc(&gSignalHandlerDisconn, gobjLib, "g_signal_handler_disconnect")
		purego.RegisterLibFunc(&gtkBinGetChild, gtkLib, "gtk_bin_get_child")
		purego.RegisterLibFunc(&gtkContainerRemove, gtkLib, "gtk_container_remove")
		purego.RegisterLibFunc(&gtkContainerAdd, gtkLib, "gtk_container_add")
		purego.RegisterLibFunc(&gtkOverlayNew, gtkLib, "gtk_overlay_new")
		purego.RegisterLibFunc(&gtkOverlayAddOverlay, gtkLib, "gtk_overlay_add_overlay")
		purego.RegisterLibFunc(&gtkOverlaySetPassThru, gtkLib, "gtk_overlay_set_overlay_pass_through")
		purego.RegisterLibFunc(&gtkGLAreaNew, gtkLib, "gtk_gl_area_new")
		purego.RegisterLibFunc(&gtkGLAreaSetHasAlpha, gtkLib, "gtk_gl_area_set_has_alpha")
		purego.RegisterLibFunc(&gtkGLAreaAttachBuffers, gtkLib, "gtk_gl_area_attach_buffers")
		purego.RegisterLibFunc(&gtkGLAreaSetAutoRender, gtkLib, "gtk_gl_area_set_auto_render")
		purego.RegisterLibFunc(&gtkGLAreaQueueRender, gtkLib, "gtk_gl_area_queue_render")
		purego.RegisterLibFunc(&gtkGLAreaMakeCurrent, gtkLib, "gtk_gl_area_make_current")
		purego.RegisterLibFunc(&gtkWidgetShowAll, gtkLib, "gtk_widget_show_all")
		purego.RegisterLibFunc(&gtkWidgetSetHexpand, gtkLib, "gtk_widget_set_hexpand")
		purego.RegisterLibFunc(&gtkWidgetSetVexpand, gtkLib, "gtk_widget_set_vexpand")
		purego.RegisterLibFunc(&gtkWidgetGetAllocWidth, gtkLib, "gtk_widget_get_allocated_width")
		purego.RegisterLibFunc(&gtkWidgetGetAllocHeight, gtkLib, "gtk_widget_get_allocated_height")
		purego.RegisterLibFunc(&gtkWidgetGetScaleFactor, gtkLib, "gtk_widget_get_scale_factor")
		purego.RegisterLibFunc(&gtkWidgetGetWindow, gtkLib, "gtk_widget_get_window")
		purego.RegisterLibFunc(&gdkWindowGetState, gtkLib, "gdk_window_get_state")

		linuxGLProcCb = purego.NewCallback(func(_ uintptr, namePtr *byte) uintptr {
			name := goStringFromPtr(namePtr)
			if name == "" {
				return 0
			}
			cname := append([]byte(name), 0)
			if eglGetProcAddress != nil {
				if p := eglGetProcAddress(&cname[0]); p != 0 {
					return p
				}
			}
			if glxGetProcAddressARB != nil {
				if p := glxGetProcAddressARB(&cname[0]); p != 0 {
					return p
				}
			}
			if linuxGLHandle != 0 {
				if sym, err := purego.Dlsym(linuxGLHandle, name); err == nil {
					return sym
				}
			}
			return 0
		})

		linuxIdleTrampCb = purego.NewCallback(func(_ uintptr) uintptr {
			linuxMainMu.Lock()
			fn := linuxMainTask
			done := linuxMainDoneCh
			linuxMainTask = nil
			linuxMainDoneCh = nil
			linuxMainMu.Unlock()
			if fn != nil {
				fn()
			}
			if done != nil {
				close(done)
			}
			return 0 // G_SOURCE_REMOVE：只执行一次
		})

		linuxQueueIdleCb = purego.NewCallback(func(surfID uintptr) uintptr {
			linuxSurfMu.RLock()
			s := linuxSurfaces[surfID]
			linuxSurfMu.RUnlock()
			if s != nil {
				s.pendingRender.Store(false)
				if !s.tornDown.Load() && s.glArea != 0 && !s.isSuspended() {
					// 全屏或窗口状态变化时可使用当前帧重绘，不必等待 libmpv 送出下一帧。
					redraw := s.forceRender.Swap(false)
					if s.renderCtx != 0 && s.updateFn != nil {
						redraw = s.updateFn(s.renderCtx)&linuxMPVRenderUpdateFrameFlag != 0 || redraw
					} else {
						redraw = true
					}
					if redraw {
						gtkGLAreaQueueRender(s.glArea)
					}
				}
			}
			return 0
		})

		linuxMPVUpdateCb = purego.NewCallback(func(surfID uintptr) uintptr {
			linuxSurfMu.RLock()
			s := linuxSurfaces[surfID]
			linuxSurfMu.RUnlock()
			if s != nil {
				s.signalRender()
			}
			return 0
		})

		// GtkGLArea::render 回调（在 GTK 主线程且 OpenGL 上下文已绑定为 current 时触发）
		linuxRenderSigCb = purego.NewCallback(func(area uintptr, _ uintptr, surfID uintptr) uintptr {
			linuxSurfMu.RLock()
			s := linuxSurfaces[surfID]
			linuxSurfMu.RUnlock()
			if s == nil || s.tornDown.Load() {
				return 1
			}
			if s.renderCtx == 0 {
				s.ensureRenderCtxOnGTK()
			}
			if s.renderCtx == 0 || s.isSuspended() {
				return 1
			}
			scale := gtkWidgetGetScaleFactor(area)
			if scale <= 0 {
				scale = 1
			}
			w := gtkWidgetGetAllocWidth(area) * scale
			h := gtkWidgetGetAllocHeight(area) * scale
			if w <= 0 || h <= 0 {
				return 1
			}
			var fboID int32
			linuxGlGetIntegerv(linuxGLFBOBinding, &fboID)
			fbo := linuxMPVGLFBO{FBO: fboID, W: w, H: h}
			flipY := int32(1)
			blockForTarget := int32(0) // 禁止在 GTK 主线程阻塞等待目标帧时间，防止与合成器帧节奏冲突导致画面来回跳动
			params := []linuxMPVRenderParam{
				{Type: linuxMPVParamGLFBO, Data: unsafe.Pointer(&fbo)},
				{Type: linuxMPVParamFlipY, Data: unsafe.Pointer(&flipY)},
				{Type: linuxMPVParamBlockForTarget, Data: unsafe.Pointer(&blockForTarget)},
				{Type: linuxMPVParamInvalid},
			}
			s.renderFn(s.renderCtx, &params[0])
			clipLinuxVideoCorners(s.win, area, w, h, scale)
			if s.reportSwapFn != nil {
				s.reportSwapFn(s.renderCtx)
			}
			return 1
		})
	})
	return linuxInitErr
}

// clipLinuxVideoCorners 清除底层视频四角的像素，与透明 WebView 的 10px 圆角对齐。
func clipLinuxVideoCorners(window, area uintptr, width, height, scale int32) {
	gdkWindow := gtkWidgetGetWindow(window)
	if gdkWindow == 0 || gdkWindowGetState(gdkWindow)&(linuxGDKMaximized|linuxGDKFullscreen) != 0 {
		return
	}
	radius := min(10*scale, width/2, height/2)
	if radius == 0 {
		return
	}

	// libmpv 绘制后重新绑定 GtkGLArea 的缓冲区。清除操作只写圆弧外侧，结束时还原 GL 状态。
	gtkGLAreaAttachBuffers(area)
	var scissor [4]int32
	var clearColor [4]float32
	var colorMask [4]uint8
	linuxGlGetIntegerv(linuxGLScissorBox, &scissor[0])
	linuxGlGetFloatv(linuxGLClearColor, &clearColor[0])
	linuxGlGetBooleanv(linuxGLColorWriteMask, &colorMask[0])
	scissorEnabled := linuxGlIsEnabled(linuxGLScissorTest) != 0
	linuxGlEnable(linuxGLScissorTest)
	linuxGlColorMask(1, 1, 1, 1)
	linuxGlClearColor(0, 0, 0, 0)

	// 按像素中心计算每行的裁切宽度，上下与左右四角对称。
	r := float64(radius)
	for y := int32(0); y < radius; y++ {
		distance := r - float64(y) - 0.5
		span := int32(math.Ceil(r - math.Sqrt(r*r-distance*distance) - 0.5))
		if span <= 0 {
			break
		}
		for _, row := range [2]int32{y, height - 1 - y} {
			linuxGlScissor(0, row, span, 1)
			linuxGlClear(linuxGLColorBuffer)
			linuxGlScissor(width-span, row, span, 1)
			linuxGlClear(linuxGLColorBuffer)
		}
	}

	linuxGlClearColor(clearColor[0], clearColor[1], clearColor[2], clearColor[3])
	linuxGlColorMask(colorMask[0], colorMask[1], colorMask[2], colorMask[3])
	linuxGlScissor(scissor[0], scissor[1], scissor[2], scissor[3])
	if !scissorEnabled {
		linuxGlDisable(linuxGLScissorTest)
	}
}

func runOnGTKMainSync(fn func()) {
	done := make(chan struct{})
	linuxMainMu.Lock()
	linuxMainTask = fn
	linuxMainDoneCh = done
	linuxMainMu.Unlock()
	gIdleAdd(linuxIdleTrampCb, 0)
	<-done
}

var (
	linuxSetlocaleOnce sync.Once
	linuxSetlocaleFn   func(category int32, locale *byte) uintptr
)

// preparePlatformForMPVCreate 在调用 mpv_create 前将进程 LC_NUMERIC 重置为 "C"。
// Linux 下 GTK3 初始化会调用 setlocale(LC_ALL, "") 将 LC_NUMERIC 设为系统区域（如 zh_CN.UTF-8），
// 而 libmpv 的 mpv_create 强制要求 LC_NUMERIC 必须为 "C"，否则直接返回 NULL。
func preparePlatformForMPVCreate() {
	linuxSetlocaleOnce.Do(func() {
		for _, name := range []string{"libc.so.6", "libc.so"} {
			lib, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err == nil {
				purego.RegisterLibFunc(&linuxSetlocaleFn, lib, "setlocale")
				return
			}
		}
	})
	if linuxSetlocaleFn != nil {
		const lcNumeric int32 = 1 // Linux glibc/musl <locale.h> LC_NUMERIC
		cLocale := []byte("C\x00")
		linuxSetlocaleFn(lcNumeric, &cLocale[0])
	}
}

func prepareEmbeddedSurface(_ uintptr) (int64, *embeddedSurface, error) {
	return 0, nil, nil
}

func attachEmbeddedSurface(windowHandle uintptr, libmpvPath string, mpvCtx uintptr) (*embeddedSurface, error) {
	if windowHandle == 0 || mpvCtx == 0 {
		return nil, fmt.Errorf("无效的 Linux GTK 窗口或 libmpv 句柄")
	}
	if err := initLinuxGTKRuntime(); err != nil {
		return nil, err
	}
	lib, err := purego.Dlopen(libmpvPath, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, fmt.Errorf("加载 libmpv render API 失败：%w", err)
	}

	var createFn func(res *uintptr, mpv uintptr, params *linuxMPVRenderParam) int32
	var setUpdateCbFn func(ctx uintptr, cb uintptr, cbCtx uintptr)
	var updateFn func(ctx uintptr) uint64
	var renderFn func(ctx uintptr, params *linuxMPVRenderParam) int32
	var reportSwapFn func(ctx uintptr)
	var freeFn func(ctx uintptr)
	purego.RegisterLibFunc(&createFn, lib, "mpv_render_context_create")
	purego.RegisterLibFunc(&setUpdateCbFn, lib, "mpv_render_context_set_update_callback")
	purego.RegisterLibFunc(&updateFn, lib, "mpv_render_context_update")
	purego.RegisterLibFunc(&renderFn, lib, "mpv_render_context_render")
	purego.RegisterLibFunc(&reportSwapFn, lib, "mpv_render_context_report_swap")
	purego.RegisterLibFunc(&freeFn, lib, "mpv_render_context_free")

	id := linuxSurfIDGen.Add(1)
	s := &embeddedSurface{
		id:            id,
		win:           windowHandle,
		mpvCtx:        mpvCtx,
		createFn:      createFn,
		setUpdateCbFn: setUpdateCbFn,
		updateFn:      updateFn,
		renderFn:      renderFn,
		reportSwapFn:  reportSwapFn,
		freeFn:        freeFn,
	}

	var setupErr error
	runOnGTKMainSync(func() {
		origChild := gtkBinGetChild(windowHandle)
		if origChild == 0 {
			setupErr = fmt.Errorf("无法获取 GTK 窗口主子视图")
			return
		}
		gObjectRef(origChild)
		gtkContainerRemove(windowHandle, origChild)

		overlay := gtkOverlayNew()
		glArea := gtkGLAreaNew()
		gtkGLAreaSetHasAlpha(glArea, true)
		gtkGLAreaSetAutoRender(glArea, false)
		gtkWidgetSetHexpand(glArea, true)
		gtkWidgetSetVexpand(glArea, true)

		// 底层挂载 GtkGLArea，顶层覆盖原透明 WebKitGTK 视图
		gtkContainerAdd(overlay, glArea)
		gtkOverlayAddOverlay(overlay, origChild)
		gtkOverlaySetPassThru(overlay, origChild, false)
		gtkContainerAdd(windowHandle, overlay)
		gObjectUnref(origChild)

		s.origChild = origChild
		s.overlay = overlay
		s.glArea = glArea

		linuxSurfMu.Lock()
		linuxSurfaces[id] = s
		linuxSurfMu.Unlock()

		sigName := []byte("render\x00")
		s.renderSigID = gSignalConnectData(glArea, &sigName[0], linuxRenderSigCb, id, 0, 0)
		gtkWidgetShowAll(overlay)
		gtkGLAreaQueueRender(glArea)
	})

	if setupErr != nil {
		return nil, setupErr
	}
	return s, nil
}

func (s *embeddedSurface) ensureRenderCtxOnGTK() {
	if s.renderCtx != 0 || s.mpvCtx == 0 {
		return
	}
	apiType := []byte("opengl\x00")
	glInit := linuxMPVGLInitParams{GetProcAddress: linuxGLProcCb}
	params := []linuxMPVRenderParam{
		{Type: linuxMPVParamAPI, Data: unsafe.Pointer(&apiType[0])},
		{Type: linuxMPVParamGLInit, Data: unsafe.Pointer(&glInit)},
		{Type: linuxMPVParamInvalid},
	}
	var rctx uintptr
	if rc := s.createFn(&rctx, s.mpvCtx, &params[0]); rc >= 0 && rctx != 0 {
		s.renderCtx = rctx
		s.setUpdateCbFn(rctx, linuxMPVUpdateCb, s.id)
	}
}

func (s *embeddedSurface) isSuspended() bool {
	until := s.suspendUntilMs.Load()
	return until > 0 && time.Now().UnixMilli() < until
}

func (s *embeddedSurface) BeginTransition(maxDur time.Duration) {
	if s == nil || s.tornDown.Load() {
		return
	}
	until := time.Now().Add(maxDur).UnixMilli()
	s.suspendUntilMs.Store(until)
	go func(expected int64) {
		time.Sleep(maxDur + 30*time.Millisecond)
		if s.suspendUntilMs.CompareAndSwap(expected, 0) {
			s.requestWindowRedraw()
		}
	}(until)
}

func (s *embeddedSurface) EndTransition() {
	if s == nil || s.tornDown.Load() {
		return
	}
	s.suspendUntilMs.Store(0)
	s.requestWindowRedraw()
}

// requestWindowRedraw 在切换窗口状态后刷新旧帧上的圆角裁切。
func (s *embeddedSurface) requestWindowRedraw() {
	s.forceRender.Store(true)
	s.signalRender()
}

func (s *embeddedSurface) signalRender() {
	if s == nil || s.tornDown.Load() || s.isSuspended() {
		return
	}
	if s.pendingRender.CompareAndSwap(false, true) {
		gIdleAdd(linuxQueueIdleCb, s.id)
	}
}

func (s *embeddedSurface) Detach() {
	if s == nil || !s.tornDown.CompareAndSwap(false, true) {
		return
	}
	linuxSurfMu.Lock()
	delete(linuxSurfaces, s.id)
	linuxSurfMu.Unlock()

	if s.renderCtx != 0 && s.setUpdateCbFn != nil {
		s.setUpdateCbFn(s.renderCtx, 0, 0)
	}

	runOnGTKMainSync(func() {
		if s.glArea != 0 && s.renderSigID != 0 {
			gSignalHandlerDisconn(s.glArea, s.renderSigID)
			s.renderSigID = 0
		}
		if s.renderCtx != 0 && s.freeFn != nil {
			if s.glArea != 0 {
				gtkGLAreaMakeCurrent(s.glArea)
			}
			s.freeFn(s.renderCtx)
			s.renderCtx = 0
		}
		if s.win != 0 && s.overlay != 0 && s.origChild != 0 {
			gObjectRef(s.origChild)
			gtkContainerRemove(s.overlay, s.origChild)
			// 父容器持有 overlay 的最后一个引用，移除后不能再使用该指针。
			gtkContainerRemove(s.win, s.overlay)
			gtkContainerAdd(s.win, s.origChild)
			gObjectUnref(s.origChild)
			gtkWidgetShowAll(s.origChild)
			s.overlay = 0
			s.glArea = 0
			s.origChild = 0
		}
	})
}

func (s *embeddedSurface) CaptureFrame() (*image.RGBA, error) {
	return nil, errSurfaceCaptureUnsupported
}
