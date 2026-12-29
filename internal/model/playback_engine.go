package model

import "runtime"

const (
	PlaybackEngineMPV      = "libmpv"
	PlaybackEngineAVPlayer = "avplayer"
)

// DefaultPlaybackEngine 返回各平台共用的默认播放内核。
func DefaultPlaybackEngine() string {
	return PlaybackEngineMPV
}

// NormalizePlaybackEngine 保留 macOS 上已保存的 AVPlayer 选择，其他情况使用默认内核。
func NormalizePlaybackEngine(engine string) string {
	if runtime.GOOS == "darwin" && engine == PlaybackEngineAVPlayer {
		return PlaybackEngineAVPlayer
	}
	return DefaultPlaybackEngine()
}
