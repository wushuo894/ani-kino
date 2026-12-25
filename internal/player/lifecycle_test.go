package player

import (
	"context"
	"errors"
	"testing"
	"time"
)

// 验证手动切换、停止都能拦截迟到的自动连播，且不会加载真实动态库。
func TestPlaybackSessionCancellation(t *testing.T) {
	m := &Manager{}
	first := m.BeginPlayback()
	second := m.BeginPlayback()
	if err := m.Play(PlayRequest{Session: first}); !errors.Is(err, context.Canceled) {
		t.Fatalf("旧请求未取消：%v", err)
	}
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := m.Play(PlayRequest{Session: second}); !errors.Is(err, context.Canceled) {
		t.Fatalf("退出后仍尝试起播：%v", err)
	}
}

// 模拟原生层占有写锁，停止操作应在等待期限内返回。
func TestStopDeadlineIncludesContextLock(t *testing.T) {
	m := &Manager{activeDone: make(chan struct{}), activeCtx: 1}
	m.ctxMu.Lock()
	defer m.ctxMu.Unlock()
	result := make(chan error, 1)
	go func() { result <- m.stopAndWait(30 * time.Millisecond) }()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("未返回超时错误")
		}
	case <-time.After(time.Second):
		t.Fatal("等待上下文锁时超时失效")
	}
}

// 模拟最终进度写入阻塞，确认实例销毁后仍不能提前开始下一集。
func TestFinishBeforeNextPlayback(t *testing.T) {
	done := make(chan struct{})
	m := &Manager{activeDone: done, activeCtx: 1}
	api := &libmpvAPI{
		waitEvent:         func(uintptr, float64) *mpvEvent { return &mpvEvent{EventID: mpvEventShutdown} },
		getPropertyString: func(uintptr, string) *byte { return nil },
		terminateDestroy:  func(uintptr) {},
	}
	m.runEventLoop(api, 1, nil, false, done, PlayRequest{OnFinished: func(float64, float64, bool) {
		if m.activeDone != done {
			t.Error("结束回调完成前丢失了等待信号")
		}
		select {
		case <-done:
			t.Error("提前发送了完成信号")
		default:
		}
	}})
	select {
	case <-done:
	default:
		t.Fatal("结束后未发送完成信号")
	}
}
