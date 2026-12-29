package model

import "runtime"

const (
	PlaybackEngineMPV      = "libmpv"
	PlaybackEngineAVPlayer = "avplayer"
)

// DefaultPlaybackEngine 返回当前平台的默认播放内核：macOS 默认使用原生 AVPlayer，其他平台使用 libmpv。
func DefaultPlaybackEngine() string {
	if runtime.GOOS == "darwin" {
		return PlaybackEngineAVPlayer
	}
	return PlaybackEngineMPV
}

// NormalizePlaybackEngine 规范化播放内核设置；非 macOS 强制回落 libmpv，空值或未知值按平台默认值处理。
func NormalizePlaybackEngine(engine string) string {
	if runtime.GOOS != "darwin" {
		return PlaybackEngineMPV
	}
	switch engine {
	case PlaybackEngineAVPlayer:
		return PlaybackEngineAVPlayer
	case PlaybackEngineMPV:
		return PlaybackEngineMPV
	default:
		return DefaultPlaybackEngine()
	}
}
