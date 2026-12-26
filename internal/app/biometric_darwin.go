//go:build darwin

package app

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	// LAPolicyDeviceOwnerAuthenticationWithBiometrics 仅使用生物识别（Touch ID），取消后由应用回退至 4 位数字密码。
	laPolicyBiometrics int64 = 1
	// LAPolicyDeviceOwnerAuthenticationWithBiometricsOrWatch 兼容配对的 Apple Watch 或 Touch ID（macOS 10.15+）。
	laPolicyBiometricsOrWatch int64 = 4

	// LAError 常见取消类错误码。
	laErrorUserCancel   int64 = -2
	laErrorUserFallback int64 = -3
	laErrorSystemCancel int64 = -4
	laErrorAppCancel    int64 = -9
)

// ErrBiometricCancelled 表示用户取消了系统触控 ID 认证。
var ErrBiometricCancelled = errors.New("biometric_cancelled")

var (
	laInitOnce sync.Once
	laInitErr  error
	laAuthMu   sync.Mutex

	laContextClass objc.Class
	nsStringClass  objc.Class

	selLAAlloc               objc.SEL
	selLAInit                objc.SEL
	selLARelease             objc.SEL
	selLAInvalidate          objc.SEL
	selLACanEvaluatePolicy   objc.SEL
	selLAEvaluatePolicy      objc.SEL
	selLAErrorCode           objc.SEL
	selNSStringUTF8          objc.SEL
	selSetLocalizedFallbackT objc.SEL
)

func initLocalAuth() error {
	laInitOnce.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/LocalAuthentication.framework/LocalAuthentication", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			laInitErr = err
			return
		}
		laContextClass = objc.GetClass("LAContext")
		nsStringClass = objc.GetClass("NSString")
		if laContextClass == 0 || nsStringClass == 0 {
			laInitErr = errors.New("LocalAuthentication 框架类不可用")
			return
		}
		selLAAlloc = objc.RegisterName("alloc")
		selLAInit = objc.RegisterName("init")
		selLARelease = objc.RegisterName("release")
		selLAInvalidate = objc.RegisterName("invalidate")
		selLACanEvaluatePolicy = objc.RegisterName("canEvaluatePolicy:error:")
		selLAEvaluatePolicy = objc.RegisterName("evaluatePolicy:localizedReason:reply:")
		selLAErrorCode = objc.RegisterName("code")
		selNSStringUTF8 = objc.RegisterName("stringWithUTF8String:")
		selSetLocalizedFallbackT = objc.RegisterName("setLocalizedFallbackTitle:")
	})
	return laInitErr
}

// makeNSString 通过 UTF-8 字节创建临时 autorelease NSString。
func makeNSString(s string) objc.ID {
	buf := append([]byte(s), 0)
	return objc.Send[objc.ID](objc.ID(nsStringClass), selNSStringUTF8, unsafe.Pointer(&buf[0]))
}

// pickAvailableBiometricPolicy 返回当前 Mac 可用的生物识别策略；不可用时返回 0。
func pickAvailableBiometricPolicy(ctx objc.ID) int64 {
	var errPtr objc.ID
	if objc.Send[bool](ctx, selLACanEvaluatePolicy, laPolicyBiometrics, unsafe.Pointer(&errPtr)) {
		return laPolicyBiometrics
	}
	errPtr = 0
	if objc.Send[bool](ctx, selLACanEvaluatePolicy, laPolicyBiometricsOrWatch, unsafe.Pointer(&errPtr)) {
		return laPolicyBiometricsOrWatch
	}
	return 0
}

// isBiometricAuthAvailable 检测当前 macOS 设备是否可用触控 ID（或 Apple Watch 解锁）。
func isBiometricAuthAvailable() bool {
	if err := initLocalAuth(); err != nil {
		return false
	}
	ctx := objc.Send[objc.ID](objc.ID(laContextClass), selLAAlloc)
	ctx = objc.Send[objc.ID](ctx, selLAInit)
	if ctx == 0 {
		return false
	}
	defer func() {
		objc.Send[struct{}](ctx, selLAInvalidate)
		objc.Send[struct{}](ctx, selLARelease)
	}()
	return pickAvailableBiometricPolicy(ctx) != 0
}

// authenticateBiometric 唤起 macOS 原生触控 ID 验证弹窗并同步等待认证结果。
func authenticateBiometric(reason string) error {
	if err := initLocalAuth(); err != nil {
		return fmt.Errorf("当前系统不支持触控 ID: %w", err)
	}

	laAuthMu.Lock()
	defer laAuthMu.Unlock()

	ctx := objc.Send[objc.ID](objc.ID(laContextClass), selLAAlloc)
	ctx = objc.Send[objc.ID](ctx, selLAInit)
	if ctx == 0 {
		return errors.New("无法初始化触控 ID 上下文")
	}
	defer func() {
		objc.Send[struct{}](ctx, selLAInvalidate)
		objc.Send[struct{}](ctx, selLARelease)
	}()

	policy := pickAvailableBiometricPolicy(ctx)
	if policy == 0 {
		return errors.New("当前设备未开启或不支持触控 ID")
	}

	// 将回退按钮置为空字符串，隐藏系统密码回退按钮，让用户取消后直接回到应用内的 4 位数字密码格。
	emptyStr := makeNSString("")
	objc.Send[struct{}](ctx, selSetLocalizedFallbackT, emptyStr)

	type authOutcome struct {
		ok   bool
		code int64
	}
	done := make(chan authOutcome, 1)
	var once sync.Once

	replyBlock := objc.NewBlock(func(_ objc.Block, success bool, errID objc.ID) {
		var code int64
		if !success && errID != 0 {
			code = objc.Send[int64](errID, selLAErrorCode)
		}
		once.Do(func() {
			done <- authOutcome{ok: success, code: code}
		})
	})
	defer replyBlock.Release()

	nsReason := makeNSString(reason)
	objc.Send[struct{}](ctx, selLAEvaluatePolicy, policy, nsReason, replyBlock)

	res := <-done
	if res.ok {
		return nil
	}
	switch res.code {
	case laErrorUserCancel, laErrorUserFallback, laErrorSystemCancel, laErrorAppCancel:
		return ErrBiometricCancelled
	default:
		return errors.New("触控 ID 验证未通过，请改用 4 位数字密码")
	}
}
