//go:build windows

package macisland

import (
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	roInitMultithreaded = 1

	mediaPlaybackStatusClosed  = 0
	mediaPlaybackStatusPlaying = 3
	mediaPlaybackStatusPaused  = 4

	mediaPlaybackTypeVideo = 2

	smtcButtonPlay        = 0
	smtcButtonPause       = 1
	smtcButtonStop        = 2
	smtcButtonFastForward = 4
	smtcButtonRewind      = 5
	smtcButtonNext        = 6
	smtcButtonPrevious    = 7

	fileAccessModeRead = 0
)

var (
	modCombase = windows.NewLazySystemDLL("combase.dll")
	modShcore  = windows.NewLazySystemDLL("shcore.dll")

	procRoInitialize           = modCombase.NewProc("RoInitialize")
	procRoGetActivationFactory = modCombase.NewProc("RoGetActivationFactory")
	procRoActivateInstance     = modCombase.NewProc("RoActivateInstance")
	procWindowsCreateString    = modCombase.NewProc("WindowsCreateString")
	procWindowsDeleteString    = modCombase.NewProc("WindowsDeleteString")
	procCreateRASOnFile        = modShcore.NewProc("CreateRandomAccessStreamOnFile")
)

var (
	iidIUnknown                             = windows.GUID{Data1: 0x00000000, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIAgileObject                         = windows.GUID{Data1: 0x94EA2B94, Data2: 0xE9CC, Data3: 0x49E0, Data4: [8]byte{0xC0, 0xFF, 0xEE, 0x64, 0xCA, 0x8F, 0x5B, 0x90}}
	iidSMTCInterop                          = windows.GUID{Data1: 0xDDB0472D, Data2: 0xC911, Data3: 0x4A1F, Data4: [8]byte{0x86, 0xD9, 0xDC, 0x3D, 0x71, 0xA9, 0x5F, 0x5A}}
	iidSMTC                                 = windows.GUID{Data1: 0x99FA3FF4, Data2: 0x1742, Data3: 0x42A6, Data4: [8]byte{0x90, 0x2E, 0x08, 0x7D, 0x41, 0xF9, 0x65, 0xEC}}
	iidSMTC2                                = windows.GUID{Data1: 0xEA98D2F6, Data2: 0x7F3C, Data3: 0x4AF2, Data4: [8]byte{0xA5, 0x86, 0x72, 0x88, 0x98, 0x08, 0xEF, 0xB1}}
	iidSMTCTimelineProperties               = windows.GUID{Data1: 0x5125316A, Data2: 0xC3A2, Data3: 0x475B, Data4: [8]byte{0x85, 0x07, 0x93, 0x53, 0x4D, 0xC8, 0x8F, 0x15}}
	iidButtonPressedEventHandler            = windows.GUID{Data1: 0x0557E996, Data2: 0x7B23, Data3: 0x5BAE, Data4: [8]byte{0xAA, 0x81, 0xEA, 0x0D, 0x67, 0x11, 0x43, 0xA4}}
	iidPlaybackPositionChangeEventHandler   = windows.GUID{Data1: 0x44E34F15, Data2: 0xBDC0, Data3: 0x50A7, Data4: [8]byte{0xAC, 0xE4, 0x39, 0xE9, 0x1F, 0xB7, 0x53, 0xF1}}
	iidIRandomAccessStream                  = windows.GUID{Data1: 0x905A0FE1, Data2: 0xBC53, Data3: 0x11DF, Data4: [8]byte{0x8C, 0x49, 0x00, 0x1E, 0x4F, 0xC6, 0x86, 0xDA}}
	iidIRandomAccessStreamReferenceStatics  = windows.GUID{Data1: 0x857309DC, Data2: 0x3FBF, Data3: 0x4E7D, Data4: [8]byte{0x98, 0x6F, 0xEF, 0x3B, 0x1A, 0x07, 0xA9, 0x64}}
)

type comObject struct {
	vtbl *uintptr
}

func (o *comObject) vtableSlot(idx uintptr) uintptr {
	return *(*uintptr)(unsafe.Pointer(uintptr(unsafe.Pointer(o.vtbl)) + idx*unsafe.Sizeof(uintptr(0))))
}

func comRelease(o *comObject) {
	if o == nil {
		return
	}
	_, _, _ = syscall.SyscallN(o.vtableSlot(2), uintptr(unsafe.Pointer(o)))
}

func comQueryInterface(o *comObject, iid *windows.GUID) (*comObject, bool) {
	if o == nil {
		return nil, false
	}
	var out *comObject
	hr, _, _ := syscall.SyscallN(o.vtableSlot(0), uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 || out == nil {
		return nil, false
	}
	return out, true
}

func newHString(s string) (uintptr, error) {
	u16, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var hs uintptr
	// UTF16FromString 包含结尾 NUL，HSTRING 长度不含 NUL
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&hs)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("WindowsCreateString failed: 0x%x", uint32(hr))
	}
	return hs, nil
}

func deleteHString(hs uintptr) {
	if hs != 0 {
		_, _, _ = procWindowsDeleteString.Call(hs)
	}
}

func roGetActivationFactory(className string, iid *windows.GUID) (*comObject, error) {
	hs, err := newHString(className)
	if err != nil {
		return nil, err
	}
	defer deleteHString(hs)
	var out *comObject
	hr, _, _ := procRoGetActivationFactory.Call(hs, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 || out == nil {
		return nil, fmt.Errorf("RoGetActivationFactory(%s) failed: 0x%x", className, uint32(hr))
	}
	return out, nil
}

func roActivateInstance(className string) (*comObject, error) {
	hs, err := newHString(className)
	if err != nil {
		return nil, err
	}
	defer deleteHString(hs)
	var out *comObject
	hr, _, _ := procRoActivateInstance.Call(hs, uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 || out == nil {
		return nil, fmt.Errorf("RoActivateInstance(%s) failed: 0x%x", className, uint32(hr))
	}
	return out, nil
}

// typedEventHandler 实现 WinRT ITypedEventHandler<TSender, TArgs> 的最小 COM 回调对象。
type typedEventHandlerVtbl struct {
	queryInterface uintptr
	addRef         uintptr
	release        uintptr
	invoke         uintptr
}

type typedEventHandler struct {
	vtbl   *typedEventHandlerVtbl
	iid    windows.GUID
	refCnt atomic.Int32
	onCall func(args *comObject)
}

var (
	handlerVtblOnce sync.Once
	handlerVtbl     typedEventHandlerVtbl
	handlerMu       sync.RWMutex
	handlerTable    = make(map[uintptr]*typedEventHandler)
)

func initHandlerVtbl() {
	handlerVtblOnce.Do(func() {
		handlerVtbl = typedEventHandlerVtbl{
			queryInterface: syscall.NewCallback(func(self uintptr, riid *windows.GUID, ppv *uintptr) uintptr {
				if ppv == nil || riid == nil {
					return 0x80004003 // E_POINTER
				}
				handlerMu.RLock()
				h := handlerTable[self]
				handlerMu.RUnlock()
				if h == nil {
					*ppv = 0
					return 0x80004002 // E_NOINTERFACE
				}
				g := *riid
				if g == iidIUnknown || g == iidIAgileObject || g == h.iid {
					h.refCnt.Add(1)
					*ppv = self
					return 0 // S_OK
				}
				*ppv = 0
				return 0x80004002 // E_NOINTERFACE
			}),
			addRef: syscall.NewCallback(func(self uintptr) uintptr {
				handlerMu.RLock()
				h := handlerTable[self]
				handlerMu.RUnlock()
				if h == nil {
					return 1
				}
				return uintptr(h.refCnt.Add(1))
			}),
			release: syscall.NewCallback(func(self uintptr) uintptr {
				handlerMu.RLock()
				h := handlerTable[self]
				handlerMu.RUnlock()
				if h == nil {
					return 0
				}
				return uintptr(h.refCnt.Add(-1))
			}),
			invoke: syscall.NewCallback(func(self, _sender uintptr, args *comObject) uintptr {
				handlerMu.RLock()
				h := handlerTable[self]
				handlerMu.RUnlock()
				if h != nil && h.onCall != nil && args != nil {
					h.onCall(args)
				}
				return 0
			}),
		}
	})
}

func newTypedEventHandler(iid windows.GUID, fn func(args *comObject)) *typedEventHandler {
	initHandlerVtbl()
	h := &typedEventHandler{
		vtbl:   &handlerVtbl,
		iid:    iid,
		onCall: fn,
	}
	h.refCnt.Store(1)
	handlerMu.Lock()
	handlerTable[uintptr(unsafe.Pointer(h))] = h
	handlerMu.Unlock()
	return h
}

type smtcCmdKind int

const (
	smtcCmdInit smtcCmdKind = iota
	smtcCmdUpdate
	smtcCmdClear
)

type smtcCmd struct {
	kind smtcCmdKind
	info NowPlayingInfo
}

type smtcController struct {
	mu       sync.Mutex
	hwnd     uintptr
	handlers RemoteHandlers
	started  bool
	cmdCh    chan smtcCmd

	// 以下字段仅在专用 COM 线程访问
	smtc          *comObject
	smtc2         *comObject
	btnHandler    *typedEventHandler
	posHandler    *typedEventHandler
	artKey        string
	artFilePath   string
	artStreamRef  *comObject
}

var smtc = &smtcController{
	cmdCh: make(chan smtcCmd, 16),
}

func (c *smtcController) startWorkerLocked() {
	if c.started {
		return
	}
	c.started = true
	go c.workerLoop()
}

func (c *smtcController) enqueue(cmd smtcCmd) {
	c.mu.Lock()
	c.startWorkerLocked()
	c.mu.Unlock()

	select {
	case c.cmdCh <- cmd:
	default:
		// 队列满时丢弃最旧一条更新，确保最新状态优先落地
		select {
		case <-c.cmdCh:
		default:
		}
		select {
		case c.cmdCh <- cmd:
		default:
		}
	}
}

func (c *smtcController) workerLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, _, _ = procRoInitialize.Call(roInitMultithreaded)

	for cmd := range c.cmdCh {
		switch cmd.kind {
		case smtcCmdInit:
			c.ensureSMTC()
		case smtcCmdUpdate:
			c.handleUpdate(cmd.info)
		case smtcCmdClear:
			c.handleClear()
		}
	}
}

func (c *smtcController) ensureSMTC() bool {
	if c.smtc != nil {
		return true
	}
	c.mu.Lock()
	hwnd := c.hwnd
	c.mu.Unlock()
	if hwnd == 0 {
		return false
	}

	interop, err := roGetActivationFactory("Windows.Media.SystemMediaTransportControls", &iidSMTCInterop)
	if err != nil {
		log.Printf("[AniKino][Windows] 获取 SMTC Interop 工厂失败：%v", err)
		return false
	}
	defer comRelease(interop)

	var ctrl *comObject
	hr, _, _ := syscall.SyscallN(interop.vtableSlot(6), uintptr(unsafe.Pointer(interop)), hwnd, uintptr(unsafe.Pointer(&iidSMTC)), uintptr(unsafe.Pointer(&ctrl)))
	if int32(hr) < 0 || ctrl == nil {
		log.Printf("[AniKino][Windows] SMTC GetForWindow 失败：0x%x", uint32(hr))
		return false
	}
	c.smtc = ctrl

	// 注册按钮回调（播放 / 暂停 / 停止 / 上一集 / 下一集 / 快进 / 快退）
	c.btnHandler = newTypedEventHandler(iidButtonPressedEventHandler, func(args *comObject) {
		var btn int32
		hrBtn, _, _ := syscall.SyscallN(args.vtableSlot(6), uintptr(unsafe.Pointer(args)), uintptr(unsafe.Pointer(&btn)))
		if int32(hrBtn) < 0 {
			return
		}
		c.mu.Lock()
		h := c.handlers
		c.mu.Unlock()
		switch btn {
		case smtcButtonPlay:
			if h.OnPlay != nil {
				go h.OnPlay()
			}
		case smtcButtonPause:
			if h.OnPause != nil {
				go h.OnPause()
			}
		case smtcButtonStop:
			if h.OnStop != nil {
				go h.OnStop()
			}
		case smtcButtonNext:
			if h.OnNext != nil {
				go h.OnNext()
			}
		case smtcButtonPrevious:
			if h.OnPrevious != nil {
				go h.OnPrevious()
			}
		case smtcButtonFastForward:
			if h.OnSkipForward != nil {
				go h.OnSkipForward(10)
			}
		case smtcButtonRewind:
			if h.OnSkipBackward != nil {
				go h.OnSkipBackward(10)
			}
		}
	})
	var btnToken int64
	_, _, _ = syscall.SyscallN(c.smtc.vtableSlot(32), uintptr(unsafe.Pointer(c.smtc)), uintptr(unsafe.Pointer(c.btnHandler)), uintptr(unsafe.Pointer(&btnToken)))

	// 可选接入 ISystemMediaTransportControls2（进度条显示 + 拖拽跳转）
	if ctrl2, ok := comQueryInterface(c.smtc, &iidSMTC2); ok {
		c.smtc2 = ctrl2
		c.posHandler = newTypedEventHandler(iidPlaybackPositionChangeEventHandler, func(args *comObject) {
			var ticks int64
			hrPos, _, _ := syscall.SyscallN(args.vtableSlot(6), uintptr(unsafe.Pointer(args)), uintptr(unsafe.Pointer(&ticks)))
			if int32(hrPos) < 0 || ticks < 0 {
				return
			}
			sec := float64(ticks) / 1e7
			c.mu.Lock()
			cb := c.handlers.OnSeek
			c.mu.Unlock()
			if cb != nil {
				go cb(sec)
			}
		})
		var posToken int64
		_, _, _ = syscall.SyscallN(c.smtc2.vtableSlot(13), uintptr(unsafe.Pointer(c.smtc2)), uintptr(unsafe.Pointer(c.posHandler)), uintptr(unsafe.Pointer(&posToken)))
	}

	return true
}

func (c *smtcController) ensureThumbnail(key string, raw []byte) *comObject {
	if key == "" || len(raw) == 0 {
		return c.artStreamRef
	}
	if key == c.artKey && c.artStreamRef != nil {
		return c.artStreamRef
	}
	path := filepath.Join(os.TempDir(), fmt.Sprintf("anikino-smtc-art-%d.img", os.Getpid()))
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return c.artStreamRef
	}
	u16Path, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return c.artStreamRef
	}

	var ras *comObject
	hr, _, _ := procCreateRASOnFile.Call(
		uintptr(unsafe.Pointer(u16Path)),
		fileAccessModeRead,
		uintptr(unsafe.Pointer(&iidIRandomAccessStream)),
		uintptr(unsafe.Pointer(&ras)),
	)
	if int32(hr) < 0 || ras == nil {
		return c.artStreamRef
	}
	defer comRelease(ras)

	statics, err := roGetActivationFactory("Windows.Storage.Streams.RandomAccessStreamReference", &iidIRandomAccessStreamReferenceStatics)
	if err != nil {
		return c.artStreamRef
	}
	defer comRelease(statics)

	var ref *comObject
	hrRef, _, _ := syscall.SyscallN(statics.vtableSlot(8), uintptr(unsafe.Pointer(statics)), uintptr(unsafe.Pointer(ras)), uintptr(unsafe.Pointer(&ref)))
	if int32(hrRef) < 0 || ref == nil {
		return c.artStreamRef
	}

	if c.artStreamRef != nil {
		comRelease(c.artStreamRef)
	}
	c.artKey = key
	c.artFilePath = path
	c.artStreamRef = ref
	return c.artStreamRef
}

func boolByte(v bool) uintptr {
	if v {
		return 1
	}
	return 0
}

func (c *smtcController) handleUpdate(info NowPlayingInfo) {
	if !c.ensureSMTC() {
		return
	}

	// 启用 SMTC 并设置按钮可用状态
	_, _, _ = syscall.SyscallN(c.smtc.vtableSlot(11), uintptr(unsafe.Pointer(c.smtc)), 1) // put_IsEnabled(true)
	_, _, _ = syscall.SyscallN(c.smtc.vtableSlot(13), uintptr(unsafe.Pointer(c.smtc)), 1) // put_IsPlayEnabled(true)
	_, _, _ = syscall.SyscallN(c.smtc.vtableSlot(15), uintptr(unsafe.Pointer(c.smtc)), 1) // put_IsStopEnabled(true)
	_, _, _ = syscall.SyscallN(c.smtc.vtableSlot(17), uintptr(unsafe.Pointer(c.smtc)), 1) // put_IsPauseEnabled(true)
	_, _, _ = syscall.SyscallN(c.smtc.vtableSlot(25), uintptr(unsafe.Pointer(c.smtc)), boolByte(info.CanPrevious))
	_, _, _ = syscall.SyscallN(c.smtc.vtableSlot(27), uintptr(unsafe.Pointer(c.smtc)), boolByte(info.CanNext))

	status := uintptr(mediaPlaybackStatusPaused)
	if info.Playing {
		status = mediaPlaybackStatusPlaying
	}
	_, _, _ = syscall.SyscallN(c.smtc.vtableSlot(7), uintptr(unsafe.Pointer(c.smtc)), status)

	// 更新媒体卡片展示信息（标题 / 副标题 / 封面）
	var updater *comObject
	hrUp, _, _ := syscall.SyscallN(c.smtc.vtableSlot(8), uintptr(unsafe.Pointer(c.smtc)), uintptr(unsafe.Pointer(&updater)))
	if int32(hrUp) >= 0 && updater != nil {
		_, _, _ = syscall.SyscallN(updater.vtableSlot(7), uintptr(unsafe.Pointer(updater)), mediaPlaybackTypeVideo)

		var videoProps *comObject
		hrVP, _, _ := syscall.SyscallN(updater.vtableSlot(13), uintptr(unsafe.Pointer(updater)), uintptr(unsafe.Pointer(&videoProps)))
		if int32(hrVP) >= 0 && videoProps != nil {
			if info.Title != "" {
				if hs, err := newHString(info.Title); err == nil {
					_, _, _ = syscall.SyscallN(videoProps.vtableSlot(7), uintptr(unsafe.Pointer(videoProps)), hs)
					deleteHString(hs)
				}
			}
			sub := info.Artist
			if info.Album != "" && info.Album != "AniKino" && sub != "" {
				sub = sub + " · " + info.Album
			}
			if sub != "" {
				if hs, err := newHString(sub); err == nil {
					_, _, _ = syscall.SyscallN(videoProps.vtableSlot(9), uintptr(unsafe.Pointer(videoProps)), hs)
					deleteHString(hs)
				}
			}
			comRelease(videoProps)
		}

		if thumb := c.ensureThumbnail(info.ArtworkKey, info.ArtworkBytes); thumb != nil {
			_, _, _ = syscall.SyscallN(updater.vtableSlot(11), uintptr(unsafe.Pointer(updater)), uintptr(unsafe.Pointer(thumb)))
		}
		_, _, _ = syscall.SyscallN(updater.vtableSlot(17), uintptr(unsafe.Pointer(updater))) // Update()
		comRelease(updater)
	}

	// 更新时间轴进度（Win11 媒体控制中心进度条）
	if c.smtc2 != nil && info.DurationSec > 0 {
		if rawTL, err := roActivateInstance("Windows.Media.SystemMediaTransportControlsTimelineProperties"); err == nil {
			if tl, ok := comQueryInterface(rawTL, &iidSMTCTimelineProperties); ok {
				endTicks := int64(info.DurationSec * 1e7)
				posTicks := int64(math.Max(0, math.Min(info.ElapsedSec, info.DurationSec)) * 1e7)
				_, _, _ = syscall.SyscallN(tl.vtableSlot(7), uintptr(unsafe.Pointer(tl)), 0)                    // put_StartTime
				_, _, _ = syscall.SyscallN(tl.vtableSlot(9), uintptr(unsafe.Pointer(tl)), uintptr(endTicks))    // put_EndTime
				_, _, _ = syscall.SyscallN(tl.vtableSlot(11), uintptr(unsafe.Pointer(tl)), 0)                   // put_MinSeekTime
				_, _, _ = syscall.SyscallN(tl.vtableSlot(13), uintptr(unsafe.Pointer(tl)), uintptr(endTicks))   // put_MaxSeekTime
				_, _, _ = syscall.SyscallN(tl.vtableSlot(15), uintptr(unsafe.Pointer(tl)), uintptr(posTicks))   // put_Position
				_, _, _ = syscall.SyscallN(c.smtc2.vtableSlot(12), uintptr(unsafe.Pointer(c.smtc2)), uintptr(unsafe.Pointer(tl)))
				comRelease(tl)
			}
			comRelease(rawTL)
		}
	}
}

func (c *smtcController) handleClear() {
	if c.artStreamRef != nil {
		comRelease(c.artStreamRef)
		c.artStreamRef = nil
	}
	if c.artFilePath != "" {
		_ = os.Remove(c.artFilePath)
		c.artFilePath = ""
	}
	c.artKey = ""

	if c.smtc == nil {
		return
	}
	var updater *comObject
	hrUp, _, _ := syscall.SyscallN(c.smtc.vtableSlot(8), uintptr(unsafe.Pointer(c.smtc)), uintptr(unsafe.Pointer(&updater)))
	if int32(hrUp) >= 0 && updater != nil {
		_, _, _ = syscall.SyscallN(updater.vtableSlot(16), uintptr(unsafe.Pointer(updater))) // ClearAll()
		_, _, _ = syscall.SyscallN(updater.vtableSlot(17), uintptr(unsafe.Pointer(updater))) // Update()
		comRelease(updater)
	}
	_, _, _ = syscall.SyscallN(c.smtc.vtableSlot(7), uintptr(unsafe.Pointer(c.smtc)), mediaPlaybackStatusClosed)
	_, _, _ = syscall.SyscallN(c.smtc.vtableSlot(11), uintptr(unsafe.Pointer(c.smtc)), 0) // put_IsEnabled(false)
}

// SetWindowHandle 注入 Windows 主窗口 HWND，供 SMTC Interop 绑定系统媒体控制。
func SetWindowHandle(hwnd uintptr) {
	smtc.mu.Lock()
	smtc.hwnd = hwnd
	smtc.mu.Unlock()
}

// InitNowPlaying 初始化 Windows SMTC 系统媒体控制。
func InitNowPlaying(handlers RemoteHandlers) {
	smtc.mu.Lock()
	smtc.handlers = handlers
	smtc.mu.Unlock()
	smtc.enqueue(smtcCmd{kind: smtcCmdInit})
}

// UpdateNowPlaying 向 Windows SMTC 同步当前播放标题、封面、进度与遥控状态。
func UpdateNowPlaying(info NowPlayingInfo) {
	smtc.enqueue(smtcCmd{kind: smtcCmdUpdate, info: info})
}

// ClearNowPlaying 停止播放时关闭 Windows SMTC 卡片并清理临时封面文件。
func ClearNowPlaying() {
	smtc.enqueue(smtcCmd{kind: smtcCmdClear})
}
