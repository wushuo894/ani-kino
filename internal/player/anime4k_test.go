package player

import (
	"slices"
	"strconv"
	"testing"
)

// TestAnime4KTracksSourceResolution 验证切集、片源分辨率变化以及播放中调整设置的边界。
func TestAnime4KTracksSourceResolution(t *testing.T) {
	properties := map[string][]byte{}
	setSize := func(width, height int) {
		properties["width"] = append([]byte(strconv.Itoa(width)), 0)
		properties["height"] = append([]byte(strconv.Itoa(height)), 0)
	}
	var updates []string
	m := &Manager{
		activeCtx:     1,
		activeLoadGen: 2,
		readyLoadGen:  1,
		playing:       true,
		api: &libmpvAPI{
			getPropertyString: func(_ uintptr, name string) *byte {
				if value := properties[name]; len(value) != 0 {
					return &value[0]
				}
				return nil
			},
			free: func(*byte) {},
			setPropertyString: func(_ uintptr, name, value string) int32 {
				if name != "glsl-shaders" {
					t.Fatalf("意外修改的属性：%s", name)
				}
				updates = append(updates, value)
				return 0
			},
		},
	}
	setSize(1920, 1080)
	m.selectAnime4KShaders([]string{"fast.glsl"})
	m.readyLoadGen = 2
	m.refreshAnime4KShaders(1, 1)
	if len(updates) != 0 {
		t.Fatalf("起播前或旧媒体事件不应启用超分：%v", updates)
	}
	m.refreshAnime4KShaders(1, 2)
	setSize(3840, 1600)
	m.refreshAnime4KShaders(1, 2)
	setSize(2160, 3840)
	m.selectAnime4KShaders([]string{"hq.glsl"})
	setSize(2560, 1440)
	m.refreshAnime4KShaders(1, 2)
	setSize(3839, 2160)
	m.refreshAnime4KShaders(1, 2)
	setSize(0, 0)
	m.refreshAnime4KShaders(1, 2)
	if want := []string{"fast.glsl", "", "hq.glsl", ""}; !slices.Equal(updates, want) {
		t.Fatalf("超分开关顺序错误：%v，预期 %v", updates, want)
	}
}
