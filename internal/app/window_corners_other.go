//go:build !windows

package app

import "github.com/egoist/mygo"

// windowCornerClip 是 Windows 10 专用的原生窗口裁剪，其余平台由现有窗口样式处理。
type windowCornerClip struct{}

func (*windowCornerClip) sync(*mygo.Window, bool) {}
