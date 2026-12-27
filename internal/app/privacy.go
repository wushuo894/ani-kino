package app

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

const privacyPinSalt = "anikino:privacy:pin:v1:"

// hashPrivacyPin 计算隐私锁 PIN 码的加盐 SHA-256 哈希。
func hashPrivacyPin(pin string) string {
	sum := sha256.Sum256([]byte(privacyPinSalt + pin))
	return hex.EncodeToString(sum[:])
}

// isSourceVisible 判断给定播放源在当前隐私锁状态下是否可见。
func (a *App) isSourceVisible(src model.MediaSource) bool {
	if !src.Hidden {
		return true
	}
	return a.privacyUnlocked.Load()
}

// filterVisibleSources 过滤出当前隐私锁状态下可见的播放源列表。
func (a *App) filterVisibleSources(list []model.MediaSource) []model.MediaSource {
	if a.privacyUnlocked.Load() {
		return list
	}
	out := make([]model.MediaSource, 0, len(list))
	for _, s := range list {
		if !s.Hidden {
			out = append(out, s)
		}
	}
	return out
}

// hiddenSourceIDSet 返回当前需要屏蔽的隐藏播放源 ID 集合（已解锁时为空）。
func (a *App) hiddenSourceIDSet() map[string]bool {
	if a.privacyUnlocked.Load() {
		return nil
	}
	list, err := a.store.ListSources()
	if err != nil {
		return nil
	}
	var hidden map[string]bool
	for _, s := range list {
		if s.Hidden {
			if hidden == nil {
				hidden = make(map[string]bool)
			}
			hidden[s.ID] = true
		}
	}
	return hidden
}

// GetPrivacyStatus 返回当前隐私锁启用状态、会话解锁状态及隐藏播放源数量。
func (a *App) GetPrivacyStatus() (model.PrivacyStatus, error) {
	hash, err := a.store.GetPrivacyPinHash()
	if err != nil {
		return model.PrivacyStatus{}, err
	}
	list, err := a.store.ListSources()
	if err != nil {
		return model.PrivacyStatus{}, err
	}
	hiddenCnt := 0
	for _, s := range list {
		if s.Hidden {
			hiddenCnt++
		}
	}
	return model.PrivacyStatus{
		LockEnabled:        hash != "",
		Unlocked:           a.privacyUnlocked.Load(),
		HiddenSourceCount:  hiddenCnt,
		BiometricAvailable: isBiometricAuthAvailable(),
	}, nil
}

// SetPrivacyPin 设置、修改或关闭隐私锁 PIN 码（newPin 为空表示关闭隐私锁）。
func (a *App) SetPrivacyPin(oldPin, newPin string) (model.PrivacyStatus, error) {
	curHash, err := a.store.GetPrivacyPinHash()
	if err != nil {
		return model.PrivacyStatus{}, err
	}
	oldPin = strings.TrimSpace(oldPin)
	newPin = strings.TrimSpace(newPin)

	if curHash != "" {
		if oldPin == "" {
			return model.PrivacyStatus{}, errors.New("请输入当前隐私锁密码")
		}
		got := hashPrivacyPin(oldPin)
		if subtle.ConstantTimeCompare([]byte(got), []byte(curHash)) != 1 {
			return model.PrivacyStatus{}, errors.New("当前隐私锁密码不正确")
		}
	}

	if newPin == "" {
		if err := a.store.SetPrivacyPinHash(""); err != nil {
			return model.PrivacyStatus{}, err
		}
		return a.GetPrivacyStatus()
	}

	if len(newPin) != 4 {
		return model.PrivacyStatus{}, errors.New("隐私锁密码需为 4 位数字")
	}
	for _, r := range newPin {
		if r < '0' || r > '9' {
			return model.PrivacyStatus{}, errors.New("隐私锁密码仅支持 4 位纯数字")
		}
	}

	if err := a.store.SetPrivacyPinHash(hashPrivacyPin(newPin)); err != nil {
		return model.PrivacyStatus{}, err
	}
	// 设置/修改密码后当前会话保持解锁态，便于用户继续调整隐藏源，随时可一键锁定或重启后自动锁定
	a.privacyUnlocked.Store(true)
	return a.GetPrivacyStatus()
}

// UnlockPrivacy 校验隐私锁 PIN 码并解锁当前会话（未设置密码时直接解锁显示隐藏播放源）。
func (a *App) UnlockPrivacy(pin string) (model.PrivacyStatus, error) {
	curHash, err := a.store.GetPrivacyPinHash()
	if err != nil {
		return model.PrivacyStatus{}, err
	}
	if curHash != "" {
		pin = strings.TrimSpace(pin)
		if pin == "" {
			return model.PrivacyStatus{}, errors.New("请输入隐私锁密码")
		}
		got := hashPrivacyPin(pin)
		if subtle.ConstantTimeCompare([]byte(got), []byte(curHash)) != 1 {
			return model.PrivacyStatus{}, errors.New("隐私锁密码错误")
		}
	}
	a.privacyUnlocked.Store(true)
	return a.GetPrivacyStatus()
}

// UnlockPrivacyWithBiometric 使用系统生物识别（macOS 触控 ID）解锁当前会话的隐私播放源。
func (a *App) UnlockPrivacyWithBiometric() (model.PrivacyStatus, error) {
	if err := authenticateBiometric("解锁已隐藏的隐私播放源"); err != nil {
		return model.PrivacyStatus{}, err
	}
	a.privacyUnlocked.Store(true)
	return a.GetPrivacyStatus()
}

// LockPrivacy 立即重新锁定隐私锁，恢复隐藏所有已隐藏的播放源。
func (a *App) LockPrivacy() (model.PrivacyStatus, error) {
	a.privacyUnlocked.Store(false)
	return a.GetPrivacyStatus()
}

// SetSourceHidden 切换单个播放源的隐藏状态；取消隐藏时若开启了隐私锁需处于已解锁状态。
func (a *App) SetSourceHidden(sourceID string, hidden bool) (model.PrivacyStatus, error) {
	sid := strings.TrimSpace(sourceID)
	if sid == "" {
		return model.PrivacyStatus{}, errors.New("缺少播放源 ID")
	}
	if !hidden {
		curHash, err := a.store.GetPrivacyPinHash()
		if err != nil {
			return model.PrivacyStatus{}, err
		}
		if curHash != "" && !a.privacyUnlocked.Load() {
			return model.PrivacyStatus{}, errors.New("请先解锁隐私锁后再取消隐藏")
		}
	}
	a.lineFailoverMu.Lock()
	src, err := a.store.GetSource(sid)
	if err != nil || src == nil {
		a.lineFailoverMu.Unlock()
		return model.PrivacyStatus{}, errors.New("未找到指定播放源")
	}
	changed := src.Hidden != hidden
	if changed {
		src.Hidden = hidden
		err = a.store.SaveSource(*src)
		delete(a.lineFailovers, sid)
	}
	a.lineFailoverMu.Unlock()
	if err != nil {
		return model.PrivacyStatus{}, err
	}
	if changed {
		a.scheduleAutoWebDAVPush("toggle-source-hidden")
	}
	return a.GetPrivacyStatus()
}
