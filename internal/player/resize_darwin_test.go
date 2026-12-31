//go:build darwin

package player

import (
	"testing"
	"time"
)

// TestLiveResizeRenderSignals 不依赖显示设备，覆盖拖动、窗口动画与销毁三种状态。
func TestLiveResizeRenderSignals(t *testing.T) {
	s := &embeddedSurface{renderCh: make(chan struct{}, 1)}
	s.inLiveResize.Store(true)
	for range 3 {
		s.signalRender()
	}
	if len(s.renderCh) != 1 {
		t.Fatal("拖动期间应保留一个待绘制帧")
	}
	<-s.renderCh
	s.suspendUntilMs.Store(time.Now().Add(time.Minute).UnixMilli())
	s.signalRender()
	if len(s.renderCh) != 0 {
		t.Fatal("全屏过渡期间仍应暂停")
	}
	s.EndTransition()
	if !s.inLiveResize.Load() || len(s.renderCh) != 1 {
		t.Fatal("结束过渡应恢复视频帧且保留拖动状态")
	}
	<-s.renderCh
	s.tornDown.Store(true)
	s.signalRender()
	if len(s.renderCh) != 0 {
		t.Fatal("销毁后不应提交渲染请求")
	}
}
