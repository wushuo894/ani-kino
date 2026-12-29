package player

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// 仅自动模式允许 GPU Next 协商 HDR；强制色调映射与关闭用不同的映射策略，且正确下发 target-peak。
func TestHDRVideoModes(t *testing.T) {
	for _, tt := range []struct {
		mode     string
		peak     int
		hint     string
		mapping  string
		wantPeak string
	}{
		{model.HDRModeAuto, 0, "auto", "auto", "auto"},
		{model.HDRModeAuto, 1000, "auto", "auto", "1000"},
		{model.HDRModeToneMap, 400, "no", "spline", "400"},
		{model.HDRModeOff, 1000, "no", "auto", "auto"},
	} {
		got := make(map[string]string)
		applyVideoProperties(model.VideoQualityOptions{HDRMode: tt.mode, HDRTargetPeak: tt.peak}, true, false,
			func(name, value string) { got[name] = value })
		if got["target-colorspace-hint"] != tt.hint || got["tone-mapping"] != tt.mapping || got["target-peak"] != tt.wantPeak {
			t.Errorf("%s HDR mode (peak=%d): got hint=%q mapping=%q peak=%q, want %q/%q/%q",
				tt.mode, tt.peak, got["target-colorspace-hint"], got["tone-mapping"], got["target-peak"], tt.hint, tt.mapping, tt.wantPeak)
		}
	}
}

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
	m.runEventLoop(api, 1, nil, false, done, PlayRequest{OnFinished: func(float64, float64, bool, bool) {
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

// 验证切集时复用活跃 mpv 实例：旧集 OnFinished 先于新集 OnStarted 执行，且不会销毁重建上下文。
func TestReuseActiveInstanceOnSwitch(t *testing.T) {
	var eventsOrder []string
	var lastCmd string
	properties := make(map[string]string)

	api := &libmpvAPI{
		libPath:           "/fake/libmpv.dylib",
		getPropertyString: func(uintptr, string) *byte { return nil },
		setPropertyString: func(_ uintptr, name, val string) int32 {
			properties[name] = val
			return 0
		},
		commandString: func(_ uintptr, cmd string) int32 {
			lastCmd = cmd
			return 0
		},
	}

	cfg := model.DefaultSettings()
	m := &Manager{
		api:                    api,
		activeCtx:              42,
		activeLoadGen:          1,
		playing:                true,
		activeWindowHandle:     100,
		activeCacheMode:        cfg.CacheMode,
		activeAudioPassthrough: cfg.AudioPassthrough,
		activeDemuxerCacheMB:   cfg.DemuxerCacheMB,
		activeReq: PlayRequest{
			EpisodeID: "ep-1",
			OnFinished: func(pos, dur float64, natural, _ bool) {
				if natural {
					t.Error("手动切集不应标记为自然播完")
				}
				eventsOrder = append(eventsOrder, "ep1-finished")
			},
		},
	}

	sess := m.BeginPlayback()
	reused, err := m.tryReuseActiveInstance(
		api,
		PlayRequest{
			Session:      sess,
			Title:        "第 2 集",
			SourceID:     "src-1",
			ItemID:       "item-1",
			EpisodeID:    "ep-2",
			TargetURL:    "http://127.0.0.1/ep2.mkv",
			WindowHandle: 100,
			StartSec:     0,
			Settings:     cfg,
			OnStarted: func() {
				eventsOrder = append(eventsOrder, "ep2-started")
			},
		},
		ResolvePreset("original"),
		model.VideoQualityOptions{HighQualityScale: true, HDRMode: model.HDRModeToneMap, VideoBrightness: 5},
		model.SubtitleStyleOptions{},
	)
	if err != nil {
		t.Fatalf("复用切集失败：%v", err)
	}
	if !reused {
		t.Fatal("预期命中活跃实例复用，但回退了新建流程")
	}
	if len(eventsOrder) != 2 || eventsOrder[0] != "ep1-finished" || eventsOrder[1] != "ep2-started" {
		t.Fatalf("切集回调顺序异常：%v", eventsOrder)
	}
	if properties["start"] != "none" {
		t.Fatalf("新集未重置 start 属性：%q", properties["start"])
	}
	wantToneMapping := "bt.2390"
	if runtime.GOOS == "windows" {
		wantToneMapping = "spline"
	}
	if properties["scale"] != "ewa_lanczossharp" || properties["tone-mapping"] != wantToneMapping || properties["brightness"] != "5" {
		t.Fatalf("复用实例未应用完整画质配置：%v", properties)
	}
	if !strings.Contains(lastCmd, "loadfile") || !strings.Contains(lastCmd, "ep2.mkv") {
		t.Fatalf("未发送预期的 loadfile replace 命令：%q", lastCmd)
	}
	if m.activeLoadGen != 2 || m.currentEpisodeID != "ep-2" {
		t.Fatalf("复用后世代或元数据未更新：gen=%d ep=%q", m.activeLoadGen, m.currentEpisodeID)
	}
}

// TestPlaybackSampleOnTimeoutAndSeek 验证无事件时仍采样，跳转结束后保留向后跳到零的位置。
func TestPlaybackSampleOnTimeoutAndSeek(t *testing.T) {
	properties := map[string][]byte{
		"time-pos": []byte("18\x00"),
		"duration": []byte("120\x00"),
		"pause":    []byte("no\x00"),
	}
	var samples []PlaybackSample
	events := []int{mpvEventFileLoaded, mpvEventPlaybackRestart, mpvEventNone, mpvEventSeek, mpvEventPlaybackRestart, mpvEventShutdown}
	index := 0
	api := &libmpvAPI{
		waitEvent: func(uintptr, float64) *mpvEvent {
			event := events[index]
			index++
			if event == mpvEventPlaybackRestart && index == 5 {
				properties["time-pos"] = []byte("0\x00")
				properties["pause"] = []byte("yes\x00")
			}
			return &mpvEvent{EventID: int32(event)}
		},
		getPropertyString: func(_ uintptr, name string) *byte {
			if value := properties[name]; len(value) != 0 {
				return &value[0]
			}
			return nil
		},
		free:             func(*byte) {},
		terminateDestroy: func(uintptr) {},
	}
	m := &Manager{activeCtx: 1, activeLoadGen: 1}
	req := PlayRequest{
		OnPlaybackSample: func(sample PlaybackSample) { samples = append(samples, sample) },
		OnFinished: func(pos, _ float64, _, _ bool) {
			if pos != 0 {
				t.Errorf("停止位置应使用回退后的零秒，实际 %v", pos)
			}
		},
	}
	m.runEventLoop(api, 1, nil, false, make(chan struct{}), req)
	if len(samples) != 2 || samples[0].PositionSec != 18 || samples[0].Seeked ||
		samples[1].PositionSec != 0 || !samples[1].Seeked || !samples[1].Paused {
		t.Fatalf("采样结果错误：%+v", samples)
	}
}
