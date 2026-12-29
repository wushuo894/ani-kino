package player

import (
	"context"
	"runtime"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestAVPlayerOptionalSubtitlesDoNotBlockVideo 覆盖发版审查中关闭字幕仍不能起播的情况。
func TestAVPlayerOptionalSubtitlesDoNotBlockVideo(t *testing.T) {
	req := PlayRequest{
		TargetURL:      "/tmp/video.mp4",
		TrackSelection: &model.PlaybackTrackSelection{SubtitlesOff: true},
		Subtitles:      []model.SubtitleTrack{{FilePath: "/tmp/video.smi", Format: "smi"}},
	}
	if requiresMPV(req) {
		t.Fatal("兼容的视频被未启用的外挂字幕拦截")
	}
	if nativeCaptionError(req.Subtitles[0], true, true) == nil {
		t.Fatal("手动选择不支持的字幕时应提示格式不兼容")
	}
	if nativeCaptionError(model.SubtitleTrack{Format: "ass"}, false, true) == nil ||
		nativeCaptionError(model.SubtitleTrack{Format: "srt"}, false, false) != nil {
		t.Fatal("只有依赖辅助组件的字幕才应提示组件缺失")
	}
}

func TestPlaySelectedAVPlayerNeverFallsBackToMPV(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅在 macOS 上测试 AVPlayer 引擎选择")
	}
	m := NewManager("", "", "", "", "")

	// 1. 不支持的容器格式（如 .webm）应直接返回 handled=true 与错误，不再回退 libmpv。
	handled, err := m.playSelectedAVPlayer(context.Background(), PlayRequest{
		TargetURL: "https://example.com/video.webm",
		Settings:  model.AppSettings{PlaybackEngine: model.PlaybackEngineAVPlayer},
	})
	if !handled || err == nil {
		t.Fatalf("unsupported container: handled=%v err=%v, want handled=true and non-nil error", handled, err)
	}

	// 2. 起播失败（例如缺少主窗口句柄）也应直接返回 handled=true 与错误，不再回退 libmpv。
	handled, err = m.playSelectedAVPlayer(context.Background(), PlayRequest{
		TargetURL: "https://example.com/video.mp4",
		Settings:  model.AppSettings{PlaybackEngine: model.PlaybackEngineAVPlayer},
	})
	if !handled || err == nil {
		t.Fatalf("startup failure: handled=%v err=%v, want handled=true and non-nil error", handled, err)
	}

	// 3. 选择 libmpv 时仍正常交由 libmpv 分支处理。
	handled, err = m.playSelectedAVPlayer(context.Background(), PlayRequest{
		TargetURL: "https://example.com/video.mp4",
		Settings:  model.AppSettings{PlaybackEngine: model.PlaybackEngineMPV},
	})
	if handled || err != nil {
		t.Fatalf("mpv selected: handled=%v err=%v, want handled=false err=nil", handled, err)
	}
}

func TestGetPlaybackStateHoldsPendingSeekTarget(t *testing.T) {
	m := NewManager("", "", "", "", "")
	m.mu.Lock()
	m.playing = true
	m.transitioning = true
	m.hasPendingSeek = true
	m.pendingSeekTarget = 600
	m.pendingSeekDuration = 1440
	m.activeNative = &nativePlayback{
		remote: true,
		state: nativePlaybackSnapshot{
			ready:    true,
			position: 45,
			duration: 1440,
		},
	}
	m.mu.Unlock()

	// 1. 旧实例仍在过渡期间，应上报目标进度 600s 且保持缓冲态不回弹旧进度 45s。
	st := m.GetPlaybackState()
	if st.PositionSec != 600 || !st.Buffering || !st.PlaybackReady {
		t.Fatalf("during handoff seek: pos=%.1f buffering=%v ready=%v, want pos=600 buffering=true ready=true",
			st.PositionSec, st.Buffering, st.PlaybackReady)
	}

	// 2. 切换间隙旧实例已卸载但新实例尚未发布时，也应保持目标进度和总时长。
	m.mu.Lock()
	m.activeNative = nil
	m.playing = false
	m.mu.Unlock()
	st = m.GetPlaybackState()
	if st.PositionSec != 600 || st.DurationSec != 1440 || !st.Buffering || !st.PlaybackReady {
		t.Fatalf("during swap gap: pos=%.1f dur=%.1f buffering=%v ready=%v",
			st.PositionSec, st.DurationSec, st.Buffering, st.PlaybackReady)
	}
}

func TestGetPlaybackStateReportsStartupProgress(t *testing.T) {
	m := NewManager("", "", "", "", "")
	m.mu.Lock()
	m.starting = make(chan struct{})
	m.mu.Unlock()

	m.setStartupProgress("正在准备视频分片", 62)
	st := m.GetPlaybackState()
	if st.StartupStage != "正在准备视频分片" || st.StartupProgress != 62 {
		t.Fatalf("startup progress = (%q, %d), want (%q, 62)", st.StartupStage, st.StartupProgress, "正在准备视频分片")
	}
}
