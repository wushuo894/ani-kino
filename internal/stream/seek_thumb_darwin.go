//go:build darwin

package stream

import (
	"errors"
	"runtime"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var releaseSeekThumbImage func(objc.ID)

var seekThumbFrameworks = sync.OnceValue(func() error {
	for _, path := range []string{
		"/System/Library/Frameworks/AVFoundation.framework/AVFoundation",
		"/System/Library/Frameworks/CoreImage.framework/CoreImage",
		"/System/Library/Frameworks/AppKit.framework/AppKit",
	} {
		if _, err := purego.Dlopen(path, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			return err
		}
	}
	cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY)
	if err != nil {
		return err
	}
	purego.RegisterLibFunc(&releaseSeekThumbImage, cg, "CGImageRelease")
	return nil
})

// seekThumbCMTime matches CoreMedia's CMTime argument layout.
type seekThumbCMTime struct {
	value int64
	scale int32
	flags uint32
	epoch int64
}

// writeNativeSeekThumb 让 AVFoundation 解码本地杜比视界并映射到 SDR，再由 Core Image 写出 sRGB JPEG。
func writeNativeSeekThumb(source string, sec float64, output string) error {
	if err := seekThumbFrameworks(); err != nil {
		return err
	}
	// 缩略图生成不需要 AppKit 主线程，但临时对象池需要在同一系统线程释放。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.Send[objc.ID](objc.ID(objc.GetClass("NSAutoreleasePool")), objc.RegisterName("new"))
	defer objc.Send[struct{}](pool, objc.RegisterName("drain"))

	urlClass := objc.ID(objc.GetClass("NSURL"))
	fileURL := func(path string) objc.ID {
		str := objc.Send[objc.ID](objc.ID(objc.GetClass("NSString")), objc.RegisterName("stringWithUTF8String:"), path)
		return objc.Send[objc.ID](urlClass, objc.RegisterName("fileURLWithPath:"), str)
	}

	asset := objc.Send[objc.ID](objc.ID(objc.GetClass("AVURLAsset")), objc.RegisterName("URLAssetWithURL:options:"), fileURL(source), objc.ID(0))
	generator := objc.Send[objc.ID](objc.ID(objc.GetClass("AVAssetImageGenerator")), objc.RegisterName("assetImageGeneratorWithAsset:"), asset)
	if generator == 0 {
		return errors.New("AVFoundation 无法创建缩略图生成器")
	}
	objc.Send[struct{}](generator, objc.RegisterName("setAppliesPreferredTrackTransform:"), true)
	objc.Send[struct{}](generator, objc.RegisterName("setMaximumSize:"), struct{ width, height float64 }{240, 240})
	tolerance := seekThumbCMTime{value: 1, scale: 2, flags: 1}
	objc.Send[struct{}](generator, objc.RegisterName("setRequestedTimeToleranceBefore:"), tolerance)
	objc.Send[struct{}](generator, objc.RegisterName("setRequestedTimeToleranceAfter:"), tolerance)
	// AVAssetImageGenerator 默认生成 SDR。经显式 sRGB 色域转换后供 WebView 显示。
	at := seekThumbCMTime{value: int64(sec * 600), scale: 600, flags: 1}
	frame := objc.Send[objc.ID](generator, objc.RegisterName("copyCGImageAtTime:actualTime:error:"), at, uintptr(0), uintptr(0))
	if frame == 0 {
		return errors.New("AVFoundation 无法读取缩略图帧")
	}
	defer releaseSeekThumbImage(frame)
	image := objc.Send[objc.ID](objc.ID(objc.GetClass("CIImage")), objc.RegisterName("imageWithCGImage:"), frame)
	colorSpace := objc.Send[objc.ID](objc.ID(objc.GetClass("NSColorSpace")), objc.RegisterName("sRGBColorSpace"))
	cgSpace := objc.Send[objc.ID](colorSpace, objc.RegisterName("CGColorSpace"))
	ciCtx := objc.Send[objc.ID](objc.ID(objc.GetClass("CIContext")), objc.RegisterName("contextWithOptions:"), objc.ID(0))
	if image == 0 || cgSpace == 0 || !objc.Send[bool](ciCtx, objc.RegisterName("writeJPEGRepresentationOfImage:toURL:colorSpace:options:error:"),
		image, fileURL(output), cgSpace, objc.ID(0), uintptr(0)) {
		return errors.New("无法生成 sRGB 缩略图")
	}
	return nil
}
