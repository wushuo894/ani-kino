//go:build !darwin

package app

import "errors"

// ErrBiometricCancelled 表示用户取消了生物识别认证。
var ErrBiometricCancelled = errors.New("biometric_cancelled")

// isBiometricAuthAvailable 非 macOS 平台暂不启用触控 ID。
func isBiometricAuthAvailable() bool {
	return false
}

// authenticateBiometric 非 macOS 平台占位实现。
func authenticateBiometric(_ string) error {
	return errors.New("当前系统不支持触控 ID")
}
