//go:build darwin

package macisland

import (
	"log"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// macOS AppKit / CoreGraphics 基础结构体。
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

type nsEdgeInsets struct {
	Top    float64
	Left   float64
	Bottom float64
	Right  float64
}

var (
	bridgeOnce     sync.Once
	bridgeReady    bool
	mainQueueAddr  uintptr
	dispatchAsyncF func(queue uintptr, ctx unsafe.Pointer, work uintptr)
	mainAsyncTramp uintptr

	mainQueueMu sync.Mutex
	mainQueueFn []func()

	// 常用基础选择器
	selAlloc              objc.SEL
	selInit               objc.SEL
	selRetain             objc.SEL
	selRelease            objc.SEL
	selAutorelease        objc.SEL
	selIsMainThread       objc.SEL
	selStringWithUTF8     objc.SEL
	selNumberWithDouble   objc.SEL
	selNumberWithInt      objc.SEL
	selDataWithBytesLen   objc.SEL
	selInitWithData       objc.SEL
	selSize               objc.SEL
	selSetTemplate        objc.SEL
	selColorWithSRGB      objc.SEL
	selCGColor            objc.SEL
	selDictionary         objc.SEL
	selSetObjectForKey    objc.SEL
	selArrayWithObject    objc.SEL
)

func ensureBridge() bool {
	bridgeOnce.Do(func() {
		sysLib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			log.Printf("[AniKino][macOS] 加载 libSystem 失败：%v", err)
			return
		}
		mainQ, err := purego.Dlsym(sysLib, "_dispatch_main_q")
		if err != nil {
			log.Printf("[AniKino][macOS] 查找 _dispatch_main_q 失败：%v", err)
			return
		}
		mainQueueAddr = mainQ
		purego.RegisterLibFunc(&dispatchAsyncF, sysLib, "dispatch_async_f")

		_, _ = purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		_, _ = purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		_, _ = purego.Dlopen("/System/Library/Frameworks/QuartzCore.framework/QuartzCore", purego.RTLD_NOW|purego.RTLD_GLOBAL)

		selAlloc = objc.RegisterName("alloc")
		selInit = objc.RegisterName("init")
		selRetain = objc.RegisterName("retain")
		selRelease = objc.RegisterName("release")
		selAutorelease = objc.RegisterName("autorelease")
		selIsMainThread = objc.RegisterName("isMainThread")
		selStringWithUTF8 = objc.RegisterName("stringWithUTF8String:")
		selNumberWithDouble = objc.RegisterName("numberWithDouble:")
		selNumberWithInt = objc.RegisterName("numberWithInteger:")
		selDataWithBytesLen = objc.RegisterName("dataWithBytes:length:")
		selInitWithData = objc.RegisterName("initWithData:")
		selSize = objc.RegisterName("size")
		selSetTemplate = objc.RegisterName("setTemplate:")
		selColorWithSRGB = objc.RegisterName("colorWithSRGBRed:green:blue:alpha:")
		selCGColor = objc.RegisterName("CGColor")
		selDictionary = objc.RegisterName("dictionary")
		selSetObjectForKey = objc.RegisterName("setObject:forKey:")
		selArrayWithObject = objc.RegisterName("arrayWithObject:")

		mainAsyncTramp = purego.NewCallback(func(_ uintptr) uintptr {
			for {
				mainQueueMu.Lock()
				if len(mainQueueFn) == 0 {
					mainQueueMu.Unlock()
					return 0
				}
				batch := mainQueueFn
				mainQueueFn = nil
				mainQueueMu.Unlock()

				for _, fn := range batch {
					if fn != nil {
						fn()
					}
				}
			}
		})

		bridgeReady = true
	})
	return bridgeReady
}

// runOnMainAsync 将闭包安全派发到 macOS 主线程执行（若当前已在主线程则直接同步执行）。
func runOnMainAsync(fn func()) {
	if fn == nil || !ensureBridge() {
		return
	}
	nsThreadCls := objc.GetClass("NSThread")
	if nsThreadCls != 0 && objc.Send[bool](objc.ID(nsThreadCls), selIsMainThread) {
		fn()
		return
	}
	mainQueueMu.Lock()
	mainQueueFn = append(mainQueueFn, fn)
	mainQueueMu.Unlock()
	dispatchAsyncF(mainQueueAddr, nil, mainAsyncTramp)
}

// nsString 从 Go 字符串创建 autoreleased NSString。
func nsString(s string) objc.ID {
	cls := objc.GetClass("NSString")
	if cls == 0 {
		return 0
	}
	b := append([]byte(s), 0)
	return objc.ID(cls).Send(selStringWithUTF8, &b[0])
}

func nsNumberDouble(v float64) objc.ID {
	cls := objc.GetClass("NSNumber")
	if cls == 0 {
		return 0
	}
	return objc.ID(cls).Send(selNumberWithDouble, v)
}

func nsNumberInt(v int64) objc.ID {
	cls := objc.GetClass("NSNumber")
	if cls == 0 {
		return 0
	}
	return objc.ID(cls).Send(selNumberWithInt, v)
}

// nsImageFromBytes 从 PNG/JPEG 字节创建 retained NSImage（调用方负责 release）。
func nsImageFromBytes(data []byte) objc.ID {
	if len(data) == 0 {
		return 0
	}
	nsDataCls := objc.GetClass("NSData")
	nsImageCls := objc.GetClass("NSImage")
	if nsDataCls == 0 || nsImageCls == 0 {
		return 0
	}
	d := objc.ID(nsDataCls).Send(selDataWithBytesLen, unsafe.Pointer(&data[0]), uintptr(len(data)))
	if d == 0 {
		return 0
	}
	img := objc.ID(nsImageCls).Send(selAlloc).Send(selInitWithData, d)
	return img
}

func nsColor(r, g, b, a float64) objc.ID {
	cls := objc.GetClass("NSColor")
	if cls == 0 {
		return 0
	}
	return objc.ID(cls).Send(selColorWithSRGB, r, g, b, a)
}

func cgColor(r, g, b, a float64) objc.ID {
	c := nsColor(r, g, b, a)
	if c == 0 {
		return 0
	}
	return c.Send(selCGColor)
}
