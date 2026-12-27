//go:build !darwin

package subtitle

import (
	"context"
	"errors"
	"runtime"

	"github.com/wushuo894/ani-kino/internal/model"
)

// CheckAISubtitleCapability 在非 macOS 平台上返回不支持 Apple 端侧模型。
func CheckAISubtitleCapability(_ string) model.AISubtitleCapability {
	return model.AISubtitleCapability{
		Platform:       runtime.GOOS,
		AppleSupported: false,
		AppleAvailable: false,
		AppleReason:    "Apple 端侧模型仅支持 macOS，请使用 OpenAI 兼容 API 或本机 Ollama",
	}
}

func translateWithAppleAI(_ context.Context, _, _ string, _ []string) ([]string, error) {
	return nil, errors.New("Apple 端侧模型仅支持 macOS，请切换为 OpenAI 兼容 API")
}
