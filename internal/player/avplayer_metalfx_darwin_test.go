//go:build darwin

package player

import (
	"testing"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

func TestMetalFXRenderCoordinates(t *testing.T) {
	initAVMetalFXRuntime()
	if !avMetalFXRuntime.ready {
		t.Skip("Metal 运行时不可用")
	}
	dev := avMetalFXRuntime.createDefaultDevice()
	if dev == 0 {
		t.Fatal("无法创建 MTLDevice")
	}
	defer avSend[struct{}](dev, "release")
	queue := avSend[objc.ID](dev, "newCommandQueue")
	defer avSend[struct{}](queue, "release")

	cs := avMetalFXRuntime.cgColorSpaceCreateWithName(avMetalFXRuntime.cgColorSpaceSRGBName)
	defer avMetalFXRuntime.cgColorSpaceRelease(cs)

	ciOpts := avSend[objc.ID](objc.ID(objc.GetClass("NSMutableDictionary")), "dictionaryWithCapacity:", 2)
	avSend[struct{}](ciOpts, "setObject:forKey:", objc.ID(cs), avMetalFXRuntime.ciContextWorkSpaceKey)
	avSend[struct{}](ciOpts, "setObject:forKey:", nsNumberBool(false), avMetalFXRuntime.ciContextCacheInterKey)
	ciCtx := avSend[objc.ID](objc.ID(objc.GetClass("CIContext")), "contextWithMTLCommandQueue:options:", queue, ciOpts)
	if ciCtx == 0 {
		t.Fatal("无法创建 CIContext")
	}

	const srcW, srcH = 64, 36
	const dstW, dstH = 128, 96

	newSharedTex := func(w, h uint64) objc.ID {
		desc := avSend[objc.ID](
			objc.ID(objc.GetClass("MTLTextureDescriptor")),
			"texture2DDescriptorWithPixelFormat:width:height:mipmapped:",
			mtlPixelFormatBGRA8Unorm, w, h, false,
		)
		avSend[struct{}](desc, "setUsage:", mtlTextureUsageShaderRead|mtlTextureUsageShaderWrite|mtlTextureUsageRenderTarget)
		avSend[struct{}](desc, "setStorageMode:", uint64(0))
		return avSend[objc.ID](dev, "newTextureWithDescriptor:", desc)
	}

	srcTex := newSharedTex(srcW, srcH)
	defer avSend[struct{}](srcTex, "release")
	dstTex := newSharedTex(dstW, dstH)
	defer avSend[struct{}](dstTex, "release")

	srcBuf := make([]byte, srcW*srcH*4)
	for y := 0; y < srcH; y++ {
		for x := 0; x < srcW; x++ {
			off := (y*srcW + x) * 4
			if y < srcH/2 {
				srcBuf[off+0], srcBuf[off+1], srcBuf[off+2], srcBuf[off+3] = 0, 0, 255, 255 // 红
			} else {
				srcBuf[off+0], srcBuf[off+1], srcBuf[off+2], srcBuf[off+3] = 255, 0, 0, 255 // 蓝
			}
		}
	}
	type mtlRegion struct {
		ox, oy, oz uint64
		w, h, d    uint64
	}
	avSend[struct{}](srcTex, "replaceRegion:mipmapLevel:withBytes:bytesPerRow:",
		mtlRegion{0, 0, 0, srcW, srcH, 1}, uint64(0), unsafe.Pointer(&srcBuf[0]), uint64(srcW*4))

	s := &avMetalFXSession{
		device:           dev,
		commandQueue:     queue,
		ciContext:        ciCtx,
		renderColorSpace: cs,
	}
	cmdBuf := avSend[objc.ID](queue, "commandBuffer")
	s.encodeFrameLocked(cmdBuf, srcTex, srcW, srcH, dstTex, dstW, dstH, avMetalFXParams{
		upscale:    true,
		aspectMode: "auto",
	})
	avSend[struct{}](cmdBuf, "commit")
	avSend[struct{}](cmdBuf, "waitUntilCompleted")

	outBuf := make([]byte, dstW*dstH*4)
	avSend[struct{}](dstTex, "getBytes:bytesPerRow:fromRegion:mipmapLevel:",
		unsafe.Pointer(&outBuf[0]), uint64(dstW*4), mtlRegion{0, 0, 0, dstW, dstH, 1}, uint64(0))

	px := func(x, y int) (b, g, r, a byte) {
		off := (y*dstW + x) * 4
		return outBuf[off], outBuf[off+1], outBuf[off+2], outBuf[off+3]
	}
	// encodeFrameLocked 内部为适配 CAMetalLayer 做了垂直翻转，因此在原始共享纹理测试中上下颜色互换、黑边仍精准对称。
	if _, _, r, a := px(64, 2); r > 10 || a < 250 {
		t.Fatalf("顶部黑边异常：r=%d a=%d", r, a)
	}
	if b, _, r, _ := px(64, 20); b < 200 || r > 50 {
		t.Fatalf("视频上半（翻转后）应为蓝色：r=%d b=%d", r, b)
	}
	if b, _, r, _ := px(64, 70); r < 200 || b > 50 {
		t.Fatalf("视频下半（翻转后）应为红色：r=%d b=%d", r, b)
	}
	if _, _, r, a := px(64, 92); r > 10 || a < 250 {
		t.Fatalf("底部黑边异常：r=%d a=%d", r, a)
	}
}
