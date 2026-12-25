//go:build windows

package player

import (
	"fmt"
	"image"
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Windows 原生视频渲染宿主层（零 cgo）：
// 在透明 WebView2 主窗口正下方创建无边框、不占任务栏、不抢焦点的底层视频宿主窗口（WS_POPUP + WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE），
// 交由 libmpv 原生 wid + vo=gpu-next + gpu-api=d3d11 渲染（满血支持 d3d11va 硬件解码、Anime4K 与 HDR），
// 并 60Hz 同步对齐主窗口客户区位置、尺寸、Z 序与最小化状态，彻底解决 WebView2 透明合成吞掉 WGL 子窗口与二次进入闪退问题。
var (
	kernel32DLL = syscall.NewLazyDLL("kernel32.dll")
	user32DLL   = syscall.NewLazyDLL("user32.dll")
	gdi32DLL    = syscall.NewLazyDLL("gdi32.dll")
	dwmapiDLL   = syscall.NewLazyDLL("dwmapi.dll")

	procGetModuleHandleW      = kernel32DLL.NewProc("GetModuleHandleW")
	procRegisterClassExW      = user32DLL.NewProc("RegisterClassExW")
	procDefWindowProcW        = user32DLL.NewProc("DefWindowProcW")
	procPeekMessageW          = user32DLL.NewProc("PeekMessageW")
	procTranslateMessage      = user32DLL.NewProc("TranslateMessage")
	procDispatchMessageW      = user32DLL.NewProc("DispatchMessageW")
	procGetClientRect         = user32DLL.NewProc("GetClientRect")
	procClientToScreen        = user32DLL.NewProc("ClientToScreen")
	procIsIconic              = user32DLL.NewProc("IsIconic")
	procIsZoomed              = user32DLL.NewProc("IsZoomed")
	procIsWindowVisible       = user32DLL.NewProc("IsWindowVisible")
	procCreateWindowExW       = user32DLL.NewProc("CreateWindowExW")
	procDestroyWindow         = user32DLL.NewProc("DestroyWindow")
	procSetWindowPos          = user32DLL.NewProc("SetWindowPos")
	procShowWindow            = user32DLL.NewProc("ShowWindow")
	procSetWindowRgn          = user32DLL.NewProc("SetWindowRgn")
	procGetDpiForWindow       = user32DLL.NewProc("GetDpiForWindow")
	procCreateRoundRectRgn    = gdi32DLL.NewProc("CreateRoundRectRgn")
	procDwmSetWindowAttribute = dwmapiDLL.NewProc("DwmSetWindowAttribute")
)

const (
	csHRedraw       = 0x0002
	csVRedraw       = 0x0001
	wsPopup         = 0x80000000
	wsVisible       = 0x10000000
	wsClipSiblings  = 0x04000000
	wsClipChildren  = 0x02000000
	wsExToolWindow  = 0x00000080
	wsExNoActivate  = 0x08000000
	swpNoActivate   = 0x0010
	swpShowWindow   = 0x0040
	swpNoZOrder     = 0x0004
	swHide          = 0
	swShowNA        = 8
	pmRemove                  = 0x0001
	colorWindowText           = 8
	dwmwaWindowCornerPref     = 33
	dwmwcpRound               = 2
	dwmwcpDoNotRound          = 1
)

// syncVideoCornerRadius 为底层视频宿主窗同步圆角：Win11 优先走 DWM 原生圆角，Win10 在非最大化时按 DPI 裁剪 10px 圆角区域。
func syncVideoCornerRadius(videoHWND, parentHWND uintptr, w, h int32) {
	if videoHWND == 0 || w <= 0 || h <= 0 {
		return
	}
	zoomed, _, _ := procIsZoomed.Call(parentHWND)
	isZoomed := zoomed != 0

	// 优先尝试 Win11 原生 DWM 圆角；若成功（hr == 0）直接交由 DWM 管理，无需 GDI 裁剪
	var pref uint32 = dwmwcpRound
	if isZoomed {
		pref = dwmwcpDoNotRound
	}
	if hr, _, _ := procDwmSetWindowAttribute.Call(
		videoHWND,
		dwmwaWindowCornerPref,
		uintptr(unsafe.Pointer(&pref)),
		unsafe.Sizeof(pref),
	); hr == 0 {
		return
	}

	// Windows 10 兜底：最大化时撤销圆角区域，常规窗口按 DPI 同步裁剪 10px 圆角与前端 CSS 对齐
	if isZoomed {
		_, _, _ = procSetWindowRgn.Call(videoHWND, 0, 1)
		return
	}
	dpi := uintptr(96)
	if procGetDpiForWindow.Find() == nil {
		if v, _, _ := procGetDpiForWindow.Call(parentHWND); v > 0 {
			dpi = v
		}
	}
	diameter := int32((20 * dpi) / 96)
	if diameter < 16 {
		diameter = 16
	}
	rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(diameter), uintptr(diameter))
	if rgn != 0 {
		// SetWindowRgn 成功后系统接管 HRGN 生命周期，不可再手动 DeleteObject
		_, _, _ = procSetWindowRgn.Call(videoHWND, rgn, 1)
	}
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winPoint struct {
	X, Y int32
}

type winMsg struct {
	HWND    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type embeddedSurface struct {
	parentHWND uintptr
	videoHWND  uintptr
	stopCh     chan struct{}
	loopDone   chan struct{}
	tornDown   atomic.Bool
}

var (
	winWndProcCb      = syscall.NewCallback(winSurfaceWndProc)
	winRegisterOnce   sync.Once
	winSurfaceClsName = "AniKinoVideoHostClass"
)

func winSurfaceWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func ensureSurfaceClassRegistered() error {
	var regErr error
	winRegisterOnce.Do(func() {
		hInst, _, _ := procGetModuleHandleW.Call(0)
		clsName, _ := syscall.UTF16PtrFromString(winSurfaceClsName)
		wc := wndClassExW{
			Size:       uint32(unsafe.Sizeof(wndClassExW{})),
			Style:      csHRedraw | csVRedraw,
			WndProc:    winWndProcCb,
			Instance:   hInst,
			Background: colorWindowText + 1, // 纯黑背景，首帧加载前不闪白
			ClassName:  clsName,
		}
		atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			if errno, ok := err.(syscall.Errno); !ok || errno != 1410 {
				regErr = fmt.Errorf("RegisterClassExW 失败：%v", err)
			}
		}
	})
	return regErr
}

func getClientScreenBounds(parentHWND uintptr) (x, y, w, h int32, visible bool) {
	iconic, _, _ := procIsIconic.Call(parentHWND)
	vis, _, _ := procIsWindowVisible.Call(parentHWND)
	if iconic != 0 || vis == 0 {
		return 0, 0, 0, 0, false
	}
	var rc winRect
	_, _, _ = procGetClientRect.Call(parentHWND, uintptr(unsafe.Pointer(&rc)))
	w = rc.Right - rc.Left
	h = rc.Bottom - rc.Top
	if w <= 0 || h <= 0 {
		return 0, 0, 0, 0, false
	}
	pt := winPoint{X: rc.Left, Y: rc.Top}
	_, _, _ = procClientToScreen.Call(parentHWND, uintptr(unsafe.Pointer(&pt)))
	return pt.X, pt.Y, w, h, true
}

func pumpWinMessages(hwnd uintptr) {
	var m winMsg
	for i := 0; i < 16; i++ {
		ret, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), hwnd, 0, 0, pmRemove)
		if ret == 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func preparePlatformForMPVCreate() {}

// prepareEmbeddedSurface 在 Windows 上创建紧贴透明主窗口正下方的 D3D11 视频宿主窗口并返回其 wid。
func prepareEmbeddedSurface(windowHandle uintptr) (int64, *embeddedSurface, error) {
	if windowHandle == 0 {
		return 0, nil, fmt.Errorf("无效的 Windows 主窗口句柄")
	}
	if err := ensureSurfaceClassRegistered(); err != nil {
		return 0, nil, err
	}

	s := &embeddedSurface{
		parentHWND: windowHandle,
		stopCh:     make(chan struct{}),
		loopDone:   make(chan struct{}),
	}

	readyCh := make(chan error, 1)
	go s.hostLoop(readyCh)
	if err := <-readyCh; err != nil {
		log.Printf("[AniKino][WinD3D] 创建底层视频宿主窗口失败：%v", err)
		return 0, nil, err
	}
	log.Printf("[AniKino][WinD3D] 底层视频宿主窗口已就绪：parent=0x%x videoHWND=0x%x", windowHandle, s.videoHWND)
	return int64(s.videoHWND), s, nil
}

// attachEmbeddedSurface 在 Windows wid 模式下不需要创建 OpenGL mpv_render_context。
func attachEmbeddedSurface(_ uintptr, _ string, _ uintptr) (*embeddedSurface, error) {
	return nil, nil
}

func (s *embeddedSurface) hostLoop(readyCh chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(s.loopDone)

	x, y, w, h, vis := getClientScreenBounds(s.parentHWND)
	if w <= 0 || h <= 0 {
		w, h = 1280, 720
	}

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString(winSurfaceClsName)
	titleName, _ := syscall.UTF16PtrFromString("AniKinoVideoHost")
	videoHWND, _, err := procCreateWindowExW.Call(
		wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(titleName)),
		wsPopup|wsVisible|wsClipSiblings|wsClipChildren,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		0, 0, hInst, 0,
	)
	if videoHWND == 0 {
		readyCh <- fmt.Errorf("CreateWindowExW 失败：%v", err)
		return
	}
	s.videoHWND = videoHWND
	if vis {
		// 精准垫在透明主窗口 parentHWND 的正下方一层，透明 WebView2 控制栏直接浮在视频上方
		_, _, _ = procSetWindowPos.Call(videoHWND, s.parentHWND, uintptr(x), uintptr(y), uintptr(w), uintptr(h), swpNoActivate|swpShowWindow)
		syncVideoCornerRadius(videoHWND, s.parentHWND, w, h)
	}
	readyCh <- nil

	ticker := time.NewTicker(16 * time.Millisecond)
	defer ticker.Stop()

	lastX, lastY, lastW, lastH := x, y, w, h
	lastVis := vis
	lastZoomed := false
	if z, _, _ := procIsZoomed.Call(s.parentHWND); z != 0 {
		lastZoomed = true
	}
	syncCounter := 0
	for {
		select {
		case <-s.stopCh:
			_, _, _ = procDestroyWindow.Call(videoHWND)
			s.videoHWND = 0
			log.Printf("[AniKino][WinD3D] 底层视频宿主窗口已销毁")
			return
		case <-ticker.C:
			pumpWinMessages(videoHWND)
			nx, ny, nw, nh, nvis := getClientScreenBounds(s.parentHWND)
			if !nvis {
				if lastVis {
					_, _, _ = procShowWindow.Call(videoHWND, swHide)
					lastVis = false
				}
				continue
			}
			syncCounter++
			nZoomed := false
			if z, _, _ := procIsZoomed.Call(s.parentHWND); z != 0 {
				nZoomed = true
			}
			if !lastVis {
				_, _, _ = procShowWindow.Call(videoHWND, swShowNA)
				_, _, _ = procSetWindowPos.Call(videoHWND, s.parentHWND, uintptr(nx), uintptr(ny), uintptr(nw), uintptr(nh), swpNoActivate)
				syncVideoCornerRadius(videoHWND, s.parentHWND, nw, nh)
				lastX, lastY, lastW, lastH, lastVis, lastZoomed = nx, ny, nw, nh, true, nZoomed
				continue
			}
			sizeOrZoomChanged := nw != lastW || nh != lastH || nZoomed != lastZoomed
			if nx != lastX || ny != lastY || sizeOrZoomChanged || syncCounter%15 == 0 {
				lastX, lastY, lastW, lastH, lastZoomed = nx, ny, nw, nh, nZoomed
				_, _, _ = procSetWindowPos.Call(videoHWND, s.parentHWND, uintptr(nx), uintptr(ny), uintptr(nw), uintptr(nh), swpNoActivate)
				if sizeOrZoomChanged {
					syncVideoCornerRadius(videoHWND, s.parentHWND, nw, nh)
				}
			}
		}
	}
}

func (s *embeddedSurface) BeginTransition(_ time.Duration) {}
func (s *embeddedSurface) EndTransition()                  {}
func (s *embeddedSurface) CaptureFrame() (*image.RGBA, error) {
	return nil, errSurfaceCaptureUnsupported
}

func (s *embeddedSurface) Detach() {
	if s == nil || !s.tornDown.CompareAndSwap(false, true) {
		return
	}
	close(s.stopCh)
	<-s.loopDone
}
