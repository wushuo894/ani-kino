//go:build darwin

package player

import (
	"math"
	"runtime"
	"testing"

	"github.com/ebitengine/purego/objc"
)

// TestAVSubtitleOverlayAboveMetal 在离屏图层树中验证画质热切换、全屏尺寸变化和旋转时的字幕层级及定位。
func TestAVSubtitleOverlayAboveMetal(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initAVMetalFXRuntime()
	pool := avSend[objc.ID](objc.ID(objc.GetClass("NSAutoreleasePool")), "new")
	defer avSend[struct{}](pool, "drain")

	// 用离屏 CALayer 提供窗口 bounds，避免为测试创建真实播放窗口。
	layerClass := objc.ID(objc.GetClass("CALayer"))
	p := darwinAVPlayer{
		view:           avSend[objc.ID](layerClass, "layer"),
		videoContainer: avSend[objc.ID](layerClass, "layer"),
		layer:          avSend[objc.ID](layerClass, "layer"),
	}
	metal := avSend[objc.ID](objc.ID(objc.GetClass("CAMetalLayer")), "layer")
	if metal == 0 || p.layer == 0 {
		t.Fatal("无法创建离屏视频层")
	}
	avSend[struct{}](p.videoContainer, "addSublayer:", p.layer)
	avSend[struct{}](p.view, "setBounds:", nsRect{Size: nsSize{Width: 960, Height: 540}})
	p.applyTransformLocked()
	// 先开画质增强再选字幕，以及已选字幕后关闭、重新开启画质增强。
	avSend[struct{}](p.videoContainer, "insertSublayer:above:", metal, p.layer)
	p.subtitleOverlay = p.newSubtitleOverlay(nil)
	for _, deg := range []int{0, 90, 180, 270} {
		if deg == 90 {
			avSend[struct{}](metal, "removeFromSuperlayer")
		} else if deg == 180 {
			avSend[struct{}](p.videoContainer, "insertSublayer:above:", metal, p.layer)
			avSend[struct{}](p.view, "setBounds:", nsRect{Size: nsSize{Width: 1920, Height: 1080}})
		}
		p.rotateDeg, p.mirror = deg, deg == 270
		p.applyTransformLocked()
		layers := avSend[objc.ID](p.videoContainer, "sublayers")
		top := avSend[objc.ID](layers, "lastObject")
		if top != p.subtitleOverlay.container || avSend[objc.ID](p.subtitleOverlay.layer, "superlayer") != top {
			t.Fatalf("旋转 %d° 时字幕未保持在视频上方", deg)
		}
		// 取非中心点比较实际映射，防止只校验尺寸却漏掉旋转方向错误。
		point := nsPoint{X: 123, Y: 235}
		video := avSend[nsPoint](p.layer, "convertPoint:toLayer:", point, p.videoContainer)
		sub := avSend[nsPoint](top, "convertPoint:toLayer:", point, p.videoContainer)
		if math.Abs(video.X-sub.X) > 0.001 || math.Abs(video.Y-sub.Y) > 0.001 {
			t.Fatalf("旋转 %d° 后视频与字幕坐标不一致：%v / %v", deg, video, sub)
		}
	}
	p.replaceSubtitleOverlay(nil)
	if avSend[objc.ID](avSend[objc.ID](p.videoContainer, "sublayers"), "lastObject") != metal {
		t.Fatal("关闭字幕后应移除整个字幕容器")
	}
}
