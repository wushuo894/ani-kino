//go:build !darwin

package player

type nativeMediaStats struct {
	videoCodec   string
	fps          float64
	colorInfo    string
	hdrEDR       bool
	audioInfo    string
	videoBitrate float64
}
