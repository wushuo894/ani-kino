package player

import (
	"errors"
	"fmt"
	"math"
)

// nativeTransport 取得当前原生实例后再调用 AppKit，避免持锁等待主线程。
func (m *Manager) nativeTransport(op nativePlayerControl, value float64) (bool, nativeControlState, error) {
	m.mu.Lock()
	active := m.activeNative
	stopping := m.stoppedManually
	m.mu.Unlock()
	if active == nil {
		return false, nativeControlState{}, nil
	}
	if stopping {
		return true, nativeControlState{}, errors.New("播放器正在停止")
	}
	state, err := active.driver.control(op, value)
	if err == nil {
		m.mu.Lock()
		if m.activeNative == active && state.revision >= active.state.revision {
			active.state.nativeControlState = state
		}
		m.mu.Unlock()
	}
	return true, state, err
}

// TogglePause 切换当前内核的暂停状态。
func (m *Manager) TogglePause() error {
	if handled, _, err := m.nativeTransport(nativeTogglePause, 0); handled {
		return err
	}
	return m.Command("cycle pause")
}

// SetPaused 设置播放或暂停，供快捷键和系统媒体控制共用。
func (m *Manager) SetPaused(paused bool) error {
	value, prop := 0.0, "no"
	if paused {
		value, prop = 1, "yes"
	}
	if handled, _, err := m.nativeTransport(nativeSetPaused, value); handled {
		return err
	}
	return m.SetProperty("pause", prop)
}

// Seek 按秒跳转，转为各内核的时间表示。
func (m *Manager) Seek(sec float64, relative bool) error {
	if math.IsNaN(sec) || math.IsInf(sec, 0) {
		return errors.New("无效的跳转时间")
	}
	m.mu.Lock()
	native := m.activeNative
	pending := m.pendingSeekNative
	target := sec
	if native != nil && relative {
		target += native.state.position
	}
	m.mu.Unlock()
	// 重建期间所有跳转都接管新会话，包括目标落回旧分片窗口或旧图层已卸载的情况。
	if pending != nil {
		return m.seekNativeMKVLive(pending, sec, relative)
	}
	if native != nil && native.files.live != nil {
		target = max(0, target)
		if !native.files.live.seekable(target) {
			return m.seekNativeMKVLive(native, sec, relative)
		}
	}
	op := nativeSeek
	if relative {
		op = nativeSeekRelative
	}
	if handled, _, err := m.nativeTransport(op, sec); handled {
		return err
	}
	if relative {
		return m.Command(fmt.Sprintf("seek %.2f relative", sec))
	}
	return m.SetProperty("time-pos", fmt.Sprintf("%.2f", sec))
}

// SetVolume 设置百分比音量，AVPlayer 使用系统的 0 至 100 范围。
func (m *Manager) SetVolume(volume int) (int, error) {
	if handled, state, err := m.nativeTransport(nativeSetVolume, float64(volume)); handled {
		return state.volume, err
	}
	return volume, m.SetProperty("volume", fmt.Sprintf("%d", volume))
}

// ToggleMute 返回本次切换后的静音状态，供应用记忆。
func (m *Manager) ToggleMute() (bool, error) {
	if handled, state, err := m.nativeTransport(nativeToggleMute, 0); handled {
		return state.muted, err
	}
	if err := m.Command("cycle mute"); err != nil {
		return false, err
	}
	return m.GetPlaybackState().Muted, nil
}

// SetSpeed 设置播放倍速（0.25x ~ 16.0x），暂停中的 AVPlayer 会在恢复时应用此值。
func (m *Manager) SetSpeed(speed float64) error {
	if math.IsNaN(speed) || math.IsInf(speed, 0) {
		return errors.New("无效的播放倍速")
	}
	speed = clampFloat(speed, 0.25, 16.0, 1.0)
	if handled, _, err := m.nativeTransport(nativeSetSpeed, speed); handled {
		return err
	}
	return m.SetProperty("speed", fmt.Sprintf("%.2f", speed))
}

// FrameStep 逐帧前进或后退一帧，两个内核统一入口。
func (m *Manager) FrameStep(forward bool) error {
	m.mu.Lock()
	active := m.activeNative
	stopping := m.stoppedManually
	m.mu.Unlock()
	if active != nil {
		if stopping {
			return errors.New("播放器正在停止")
		}
		delta := -1
		if forward {
			delta = 1
		}
		state, err := active.driver.stepFrame(delta)
		if err == nil {
			m.mu.Lock()
			if m.activeNative == active && state.revision >= active.state.revision {
				active.state.nativeControlState = state
			}
			m.mu.Unlock()
		}
		return err
	}
	if forward {
		return m.Command("frame-step")
	}
	return m.Command("frame-back-step")
}

// AddSubDelay 微调字幕时间轴延迟（秒），正值延后出现、负值提前出现。
func (m *Manager) AddSubDelay(delta float64) error {
	if math.IsNaN(delta) || math.IsInf(delta, 0) {
		return errors.New("无效的字幕延迟值")
	}
	m.mu.Lock()
	active := m.activeNative
	if active != nil {
		next := math.Round((m.nativeSubDelay+delta)*10) / 10
		if next < -30 {
			next = -30
		} else if next > 30 {
			next = 30
		}
		m.nativeSubDelay = next
		m.mu.Unlock()
		active.driver.setSubDelay(next)
		return nil
	}
	m.mu.Unlock()
	return m.Command(fmt.Sprintf("add sub-delay %.2f", delta))
}

// ToggleABLoop 依次循环切换 A 点 -> B 点 -> 清除 A-B 循环。
func (m *Manager) ToggleABLoop() error {
	m.mu.Lock()
	active := m.activeNative
	if active != nil {
		pos := active.state.position
		switch {
		case m.nativeABLoopA < 0:
			m.nativeABLoopA = pos
			m.nativeABLoopB = -1
		case m.nativeABLoopB < 0:
			a, b := m.nativeABLoopA, pos
			if b < a {
				a, b = b, a
			}
			if b-a < 0.2 {
				b = a + 0.5
			}
			m.nativeABLoopA, m.nativeABLoopB = a, b
		default:
			m.nativeABLoopA, m.nativeABLoopB = -1, -1
		}
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()
	return m.Command("ab-loop")
}

// TogglePiP 切换 macOS 原生 AVPlayer 画中画（仅 AVPlayer 会话支持）。
func (m *Manager) TogglePiP() (bool, error) {
	m.mu.Lock()
	active := m.activeNative
	m.mu.Unlock()
	if active == nil {
		return false, errors.New("原生画中画仅在使用 AVPlayer 内核播放时可用")
	}
	return active.driver.togglePiP()
}
