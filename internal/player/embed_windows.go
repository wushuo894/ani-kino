//go:build windows

package player

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Windows 原生单窗口视频渲染层（零 cgo，通过 user32 / gdi32 / opengl32 在主窗口底层创建 WGL 上下文供 libmpv Render API 渲染）。
var (
	user32DLL   = syscall.NewLazyDLL("user32.dll")
	gdi32DLL    = syscall.NewLazyDLL("gdi32.dll")
	opengl32DLL = syscall.NewLazyDLL("opengl32.dll")

	procGetClientRect       = user32DLL.NewProc("GetClientRect")
	procGetDC               = user32DLL.NewProc("GetDC")
	procReleaseDC           = user32DLL.NewProc("ReleaseDC")
	procCreateWindowExW     = user32DLL.NewProc("CreateWindowExW")
	procDestroyWindow       = user32DLL.NewProc("DestroyWindow")
	procSetWindowPos        = user32DLL.NewProc("SetWindowPos")
	procChoosePixelFormat   = gdi32DLL.NewProc("ChoosePixelFormat")
	procSetPixelFormat      = gdi32DLL.NewProc("SetPixelFormat")
	procSwapBuffers         = gdi32DLL.NewProc("SwapBuffers")
	procWglCreateContext    = opengl32DLL.NewProc("wglCreateContext")
	procWglDeleteContext    = opengl32DLL.NewProc("wglDeleteContext")
	procWglMakeCurrent      = opengl32DLL.NewProc("wglMakeCurrent")
	procWglGetProcAddress   = opengl32DLL.NewProc("wglGetProcAddress")
	procWinGlGetIntegerv    = opengl32DLL.NewProc("glGetIntegerv")
)

const (
	wsChild            = 0x40000000
	wsVisible          = 0x10000000
	wsClipSiblings     = 0x04000000
	wsClipChildren     = 0x02000000
	wsExTransparent    = 0x00000020
	hwndBottom         = 1
	swpNoActivate      = 0x0010
	pfdDrawToWindow    = 0x00000004
	pfdSupportOpenGL   = 0x00000020
	pfdDoubleBuffer    = 0x00000001
	pfdTypeRGBA        = 0
	pfdMainPlane       = 0
	winGLFBOBinding    = 0x8CA6
	winMPVParamInvalid = 0
	winMPVParamAPI     = 1
	winMPVParamGLInit  = 2
	winMPVParamGLFBO   = 3
	winMPVParamFlipY   = 4
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

type pixelFormatDescriptor struct {
	Size           uint16
	Version        uint16
	Flags          uint32
	PixelType      byte
	ColorBits      byte
	RedBits        byte
	RedShift       byte
	GreenBits      byte
	GreenShift     byte
	BlueBits       byte
	BlueShift      byte
	AlphaBits      byte
	AlphaShift     byte
	AccumBits      byte
	AccumRedBits   byte
	AccumGreenBits byte
	AccumBlueBits  byte
	AccumAlphaBits byte
	DepthBits      byte
	StencilBits    byte
	AuxBuffers     byte
	LayerType      byte
	Reserved       byte
	LayerMask      uint32
	VisibleMask    uint32
	DamageMask     uint32
}

type winMPVRenderParam struct {
	Type int32
	_    int32
	Data unsafe.Pointer
}

type winMPVGLInitParams struct {
	GetProcAddress    uintptr
	GetProcAddressCtx unsafe.Pointer
}

type winMPVGLFBO struct {
	FBO            int32
	W              int32
	H              int32
	InternalFormat int32
}

type embeddedSurface struct {
	parentHWND     uintptr
	childHWND      uintptr
	hdc            uintptr
	hglrc          uintptr
	renderCtx      uintptr
	setUpdateCbFn  uintptr
	renderFn       uintptr
	freeFn         uintptr
	renderCh       chan struct{}
	stopCh         chan struct{}
	loopDone       chan struct{}
	suspendUntilMs atomic.Int64
	tornDown       atomic.Bool
}

var (
	winProcCallback  = syscall.NewCallback(winGetGLProc)
	winUpdateCb      = syscall.NewCallback(winOnMPVUpdate)
	winActiveSurface atomic.Pointer[embeddedSurface]
)

func winGetGLProc(_ uintptr, namePtr uintptr) uintptr {
	name := goStringFromPtr(namePtr)
	if name == "" {
		return 0
	}
	cname, err := syscall.BytePtrFromString(name)
	if err != nil {
		return 0
	}
	addr, _, _ := procWglGetProcAddress.Call(uintptr(unsafe.Pointer(cname)))
	if addr > 3 && addr != ^uintptr(0) {
		return addr
	}
	proc := opengl32DLL.NewProc(name)
	if proc.Find() == nil {
		return proc.Addr()
	}
	return 0
}

func winOnMPVUpdate(_ uintptr) uintptr {
	if s := winActiveSurface.Load(); s != nil {
		s.signalRender()
	}
	return 0
}

func attachEmbeddedSurface(windowHandle uintptr, libmpvPath string, mpvCtx uintptr) (*embeddedSurface, error) {
	if windowHandle == 0 || mpvCtx == 0 {
		return nil, fmt.Errorf("无效的 Windows 窗口或 libmpv 句柄")
	}
	dll := syscall.NewLazyDLL(libmpvPath)
	createProc := dll.NewProc("mpv_render_context_create")
	setCbProc := dll.NewProc("mpv_render_context_set_update_callback")
	renderProc := dll.NewProc("mpv_render_context_render")
	freeProc := dll.NewProc("mpv_render_context_free")
	if err := createProc.Find(); err != nil {
		return nil, fmt.Errorf("未找到 mpv_render_context_create：%w", err)
	}

	var rc winRect
	_, _, _ = procGetClientRect.Call(windowHandle, uintptr(unsafe.Pointer(&rc)))
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w <= 0 {
		w = 1280
	}
	if h <= 0 {
		h = 720
	}

	clsName, _ := syscall.UTF16PtrFromString("STATIC")
	titleName, _ := syscall.UTF16PtrFromString("AniKinoVideoSurface")
	child, _, err := procCreateWindowExW.Call(
		wsExTransparent,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(titleName)),
		wsChild|wsVisible|wsClipSiblings|wsClipChildren,
		0, 0, uintptr(w), uintptr(h),
		windowHandle, 0, 0, 0,
	)
	if child == 0 {
		return nil, fmt.Errorf("创建 Windows 视频子窗口失败：%v", err)
	}
	// 置底，使上层透明 WebView2（Vue 播放页）位于视频层之上
	_, _, _ = procSetWindowPos.Call(child, hwndBottom, 0, 0, uintptr(w), uintptr(h), swpNoActivate)

	s := &embeddedSurface{
		parentHWND:    windowHandle,
		childHWND:     child,
		setUpdateCbFn: setCbProc.Addr(),
		renderFn:      renderProc.Addr(),
		freeFn:        freeProc.Addr(),
		renderCh:      make(chan struct{}, 1),
		stopCh:        make(chan struct{}),
		loopDone:      make(chan struct{}),
	}

	initErrCh := make(chan error, 1)
	go s.renderLoop(createProc.Addr(), mpvCtx, initErrCh)
	if initErr := <-initErrCh; initErr != nil {
		_, _, _ = procDestroyWindow.Call(child)
		return nil, initErr
	}
	return s, nil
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
			s.signalRender()
		}
	}(until)
}

func (s *embeddedSurface) EndTransition() {
	if s == nil || s.tornDown.Load() {
		return
	}
	s.suspendUntilMs.Store(0)
	s.signalRender()
}

func (s *embeddedSurface) signalRender() {
	if s == nil || s.tornDown.Load() {
		return
	}
	until := s.suspendUntilMs.Load()
	if until > 0 && time.Now().UnixMilli() < until {
		return
	}
	select {
	case s.renderCh <- struct{}{}:
	default:
	}
}

func (s *embeddedSurface) renderLoop(createAddr, mpvCtx uintptr, initErrCh chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(s.loopDone)

	hdc, _, _ := procGetDC.Call(s.childHWND)
	if hdc == 0 {
		initErrCh <- fmt.Errorf("获取 Windows 设备上下文（DC）失败")
		return
	}
	s.hdc = hdc

	pfd := pixelFormatDescriptor{
		Size:      uint16(unsafe.Sizeof(pixelFormatDescriptor{})),
		Version:   1,
		Flags:     pfdDrawToWindow | pfdSupportOpenGL | pfdDoubleBuffer,
		PixelType: pfdTypeRGBA,
		ColorBits: 32,
		AlphaBits: 8,
		DepthBits: 24,
		LayerType: pfdMainPlane,
	}
	pf, _, _ := procChoosePixelFormat.Call(hdc, uintptr(unsafe.Pointer(&pfd)))
	if pf == 0 {
		_, _, _ = procReleaseDC.Call(s.childHWND, hdc)
		initErrCh <- fmt.Errorf("ChoosePixelFormat 失败")
		return
	}
	ok, _, _ := procSetPixelFormat.Call(hdc, pf, uintptr(unsafe.Pointer(&pfd)))
	if ok == 0 {
		_, _, _ = procReleaseDC.Call(s.childHWND, hdc)
		initErrCh <- fmt.Errorf("SetPixelFormat 失败")
		return
	}
	hglrc, _, _ := procWglCreateContext.Call(hdc)
	if hglrc == 0 {
		_, _, _ = procReleaseDC.Call(s.childHWND, hdc)
		initErrCh <- fmt.Errorf("wglCreateContext 失败")
		return
	}
	s.hglrc = hglrc
	_, _, _ = procWglMakeCurrent.Call(hdc, hglrc)

	apiType := []byte("opengl\x00")
	glInit := winMPVGLInitParams{GetProcAddress: winProcCallback}
	params := []winMPVRenderParam{
		{Type: winMPVParamAPI, Data: unsafe.Pointer(&apiType[0])},
		{Type: winMPVParamGLInit, Data: unsafe.Pointer(&glInit)},
		{Type: winMPVParamInvalid},
	}
	var rctx uintptr
	rc, _, _ := syscall.SyscallN(createAddr, uintptr(unsafe.Pointer(&rctx)), mpvCtx, uintptr(unsafe.Pointer(&params[0])))
	if int32(rc) < 0 || rctx == 0 {
		_, _, _ = procWglMakeCurrent.Call(0, 0)
		_, _, _ = procWglDeleteContext.Call(hglrc)
		_, _, _ = procReleaseDC.Call(s.childHWND, hdc)
		initErrCh <- fmt.Errorf("创建 Windows libmpv OpenGL 上下文失败（错误码 %d）", int32(rc))
		return
	}
	s.renderCtx = rctx
	winActiveSurface.Store(s)
	_, _, _ = syscall.SyscallN(s.setUpdateCbFn, rctx, winUpdateCb, 0)
	initErrCh <- nil

	var lastW, lastH int32
	for {
		select {
		case <-s.stopCh:
			_, _, _ = syscall.SyscallN(s.setUpdateCbFn, rctx, 0, 0)
			_, _, _ = syscall.SyscallN(s.freeFn, rctx)
			_, _, _ = procWglMakeCurrent.Call(0, 0)
			_, _, _ = procWglDeleteContext.Call(hglrc)
			_, _, _ = procReleaseDC.Call(s.childHWND, hdc)
			return
		case <-s.renderCh:
			if s.tornDown.Load() {
				continue
			}
			var rect winRect
			_, _, _ = procGetClientRect.Call(s.parentHWND, uintptr(unsafe.Pointer(&rect)))
			w := rect.Right - rect.Left
			h := rect.Bottom - rect.Top
			if w <= 0 || h <= 0 {
				continue
			}
			if w != lastW || h != lastH {
				lastW, lastH = w, h
				_, _, _ = procSetWindowPos.Call(s.childHWND, hwndBottom, 0, 0, uintptr(w), uintptr(h), swpNoActivate)
			}
			var fboID int32
			_, _, _ = procWinGlGetIntegerv.Call(winGLFBOBinding, uintptr(unsafe.Pointer(&fboID)))
			fbo := winMPVGLFBO{FBO: fboID, W: w, H: h}
			flipY := int32(1)
			rParams := []winMPVRenderParam{
				{Type: winMPVParamGLFBO, Data: unsafe.Pointer(&fbo)},
				{Type: winMPVParamFlipY, Data: unsafe.Pointer(&flipY)},
				{Type: winMPVParamInvalid},
			}
			_, _, _ = syscall.SyscallN(s.renderFn, rctx, uintptr(unsafe.Pointer(&rParams[0])))
			_, _, _ = procSwapBuffers.Call(hdc)
		}
	}
}

func (s *embeddedSurface) Detach() {
	if s == nil || !s.tornDown.CompareAndSwap(false, true) {
		return
	}
	winActiveSurface.CompareAndSwap(s, nil)
	close(s.stopCh)
	<-s.loopDone
	if s.childHWND != 0 {
		_, _, _ = procDestroyWindow.Call(s.childHWND)
		s.childHWND = 0
	}
}
