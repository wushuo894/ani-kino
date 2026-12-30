package player

import (
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestSubtitleAvoidanceRestoresPosition 模拟控制栏显隐与显示期间修改字幕位置。
func TestSubtitleAvoidanceRestoresPosition(t *testing.T) {
	var position string
	m := &Manager{
		activeCtx:      1,
		currentSubOpts: model.SubtitleStyleOptions{SubScale: 1, SubPos: 100},
		api: &libmpvAPI{setPropertyString: func(_ uintptr, name, value string) int32 {
			if name == "sub-pos" {
				position = value
			}
			return 0
		}},
	}

	m.SetSubtitleAvoidance(117, 600)
	if position != "80" || m.currentSubOpts.SubPos != 100 {
		t.Fatalf("控制栏应临时抬高字幕，实际位置 %s，设置位置 %d", position, m.currentSubOpts.SubPos)
	}
	if err := m.ApplySubtitleStyleLive(model.SubtitleStyleOptions{SubScale: 1, SubPos: 95}); err != nil {
		t.Fatal(err)
	}
	if position != "80" {
		t.Fatalf("修改设置后应继续避让控制栏，实际位置 %s", position)
	}
	m.SetSubtitleAvoidance(0, 600)
	if position != "95" {
		t.Fatalf("隐藏控制栏后应恢复新设置，实际位置 %s", position)
	}
	if err := m.ApplySubtitleStyleLive(model.SubtitleStyleOptions{SubScale: 1, SubPos: 60}); err != nil {
		t.Fatal(err)
	}
	m.SetSubtitleAvoidance(117, 600)
	if position != "60" {
		t.Fatalf("已高于控制栏的字幕应维持原位，实际位置 %s", position)
	}
}
