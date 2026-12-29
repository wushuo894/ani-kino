//go:build !darwin

package stream

import "errors"

// writeNativeSeekThumb 只在提供 AVFoundation 的系统可用。
func writeNativeSeekThumb(_ string, _ float64, _ string) error {
	return errors.New("系统没有可用的原生杜比视界缩略图解码器")
}
