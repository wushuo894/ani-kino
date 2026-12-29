//go:build darwin

package player

import (
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// 无 EDR 余量时停在 SDR 白；可用峰值向下取整，避免超出显示器余量。
func TestEDRPeakNits(t *testing.T) {
	for _, tt := range []struct {
		headroom float64
		want     int
	}{{0, 203}, {1, 203}, {1.1, 220}, {2, 405}, {4, 810}} {
		if got := edrPeakNits(tt.headroom); got != tt.want {
			t.Errorf("edrPeakNits(%v) = %d, want %d", tt.headroom, got, tt.want)
		}
	}
}

// 测试 OpenGL 的兼容曲线和线性 EDR 输出对 SDR ICC 转换的隔离。
func TestEDRVideoOptions(t *testing.T) {
	opts := model.VideoQualityOptions{HDRMode: model.HDRModeToneMap, ICCProfileAuto: true}
	properties := map[string]string{}
	applyVideoProperties(opts, false, true, func(name, value string) { properties[name] = value })
	if properties["icc-profile-auto"] != "no" || properties["tone-mapping"] != "bt.2390" {
		t.Fatalf("unexpected OpenGL HDR properties: %v", properties)
	}
	restoreSDROutput(true, func(name, value string) bool { properties[name] = value; return true })
	if properties["target-trc"] != "auto" || properties["target-peak"] != "auto" || properties["icc-profile-auto"] != "yes" {
		t.Fatalf("unexpected restored SDR properties: %v", properties)
	}
}
