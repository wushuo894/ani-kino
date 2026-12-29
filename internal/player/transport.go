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
	target := sec
	if native != nil && relative {
		target += native.state.position
	}
	m.mu.Unlock()
	if native != nil && native.files.live != nil {
		target = max(0, target)
		if !native.files.live.seekable(target) {
			return m.switchFromNative(native, "", nil, &target)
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

// SetSpeed 设置播放倍速，暂停中的 AVPlayer 会在恢复时应用此值。
func (m *Manager) SetSpeed(speed float64) error {
	if math.IsNaN(speed) || math.IsInf(speed, 0) {
		return errors.New("无效的播放倍速")
	}
	if handled, _, err := m.nativeTransport(nativeSetSpeed, speed); handled {
		return err
	}
	return m.SetProperty("speed", fmt.Sprintf("%.2f", speed))
}
