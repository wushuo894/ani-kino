package model

import (
	"slices"
	"strings"
)

var subtitleExtensions = []string{
	"ass", "ssa", "srt", "subrip", "vtt", "webvtt", "sup", "pgs", "idx", "sub", "dvbsub", "mks",
	"smi", "sami", "mpl", "mpl2", "jss", "rt", "lrc", "scc", "stl", "aqt", "pjs",
	"ttml", "dfxp", "imsc",
}

// SubtitleFileExtensions 统一文件扫描、拖入和打开对话框的字幕扩展名。
func SubtitleFileExtensions() []string {
	return slices.Clone(subtitleExtensions)
}

// IsSubtitleExtension 判断是否为可交给内置播放器解析的外挂字幕扩展名。
func IsSubtitleExtension(ext string) bool {
	return slices.Contains(subtitleExtensions, strings.ToLower(strings.TrimPrefix(ext, ".")))
}
