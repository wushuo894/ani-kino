package player

import "strings"

// AVPlayerFormat 描述容器进入 AVPlayer 前需要的处理。
type AVPlayerFormat uint8

const (
	AVPlayerNative AVPlayerFormat = iota
	AVPlayerMP4
	AVPlayerMatroska
	AVPlayerMPEGTS
	AVPlayerISO
	AVPlayerRequiresMPV
)

// ClassifyAVPlayerFormat 供播放器分流与应用侧远程代理使用同一份容器规则。
func ClassifyAVPlayerFormat(ext string) AVPlayerFormat {
	switch strings.ToLower(ext) {
	case ".mp4":
		return AVPlayerMP4
	case ".mkv":
		return AVPlayerMatroska
	case ".ts", ".m2ts":
		return AVPlayerMPEGTS
	case ".iso":
		return AVPlayerISO
	case ".mk3d", ".avi", ".flv", ".wmv", ".rmvb", ".webm", ".mpg", ".mpeg", ".ogv", ".mpd":
		return AVPlayerRequiresMPV
	default:
		return AVPlayerNative
	}
}

// UsesRangeProxy 判断远程源是否需要支持探测与跳转的回源入口。
func (format AVPlayerFormat) UsesRangeProxy() bool {
	return format == AVPlayerMP4 || format == AVPlayerMatroska || format == AVPlayerMPEGTS
}
