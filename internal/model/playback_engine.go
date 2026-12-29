package model

const (
	PlaybackEngineMPV      = "libmpv"
	PlaybackEngineAVPlayer = "avplayer"
)

// NormalizePlaybackEngine 为旧设置和未知值保留 libmpv 默认内核。
func NormalizePlaybackEngine(engine string) string {
	if engine == PlaybackEngineAVPlayer {
		return PlaybackEngineAVPlayer
	}
	return PlaybackEngineMPV
}
