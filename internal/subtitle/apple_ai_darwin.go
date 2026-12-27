//go:build darwin

package subtitle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const appleHelperVersion = "v1"

// appleHelperSwiftSrc 是轻量级 macOS 系统端侧模型桥接源码（基于 Apple FoundationModels，纯 Swift 编译为独立 CLI，保持主程序零 CGO）。
const appleHelperSwiftSrc = `
import Foundation
#if canImport(FoundationModels)
import FoundationModels
#endif

struct CheckOutput: Codable {
    let available: Bool
    let reason: String
}

struct TranslateInput: Codable {
    let instructions: String
    let prompt: String
}

struct TranslateOutput: Codable {
    let content: String
    let error: String?
}

func printJSON<T: Encodable>(_ value: T) {
    let encoder = JSONEncoder()
    if let data = try? encoder.encode(value), let str = String(data: data, encoding: .utf8) {
        print(str)
    }
}

@main
struct AniKinoAppleAIHelper {
    static func main() async {
        let mode = CommandLine.arguments.count > 1 ? CommandLine.arguments[1] : "check"

        #if canImport(FoundationModels)
        if #available(macOS 26.0, *) {
            let model = SystemLanguageModel.default
            switch model.availability {
            case .available:
                if mode == "check" {
                    printJSON(CheckOutput(available: true, reason: "Apple 端侧基础模型已就绪"))
                    return
                }
                let stdinData = FileHandle.standardInput.readDataToEndOfFile()
                guard let req = try? JSONDecoder().decode(TranslateInput.self, from: stdinData) else {
                    printJSON(TranslateOutput(content: "", error: "无效的翻译输入载荷"))
                    return
                }
                do {
                    let session = LanguageModelSession(instructions: req.instructions)
                    let resp = try await session.respond(to: req.prompt)
                    printJSON(TranslateOutput(content: resp.content, error: nil))
                } catch {
                    printJSON(TranslateOutput(content: "", error: "Apple 端侧模型推理失败：\(error.localizedDescription)"))
                }
                return
            case .unavailable(let reason):
                let msg: String
                switch reason {
                case .deviceNotEligible:
                    msg = "当前 Mac 硬件不支持 Apple Intelligence"
                case .appleIntelligenceNotEnabled:
                    msg = "请在「系统设置 → Apple 智能与 Siri」中开启 Apple Intelligence"
                case .modelNotReady:
                    msg = "系统端侧模型正在后台下载或准备中，请稍后再试"
                @unknown default:
                    msg = "Apple 端侧模型暂不可用（\(reason)）"
                }
                if mode == "check" {
                    printJSON(CheckOutput(available: false, reason: msg))
                } else {
                    printJSON(TranslateOutput(content: "", error: msg))
                }
                return
            }
        }
        #endif

        let fallback = "需要 macOS 26 及以上版本并支持 Apple Intelligence"
        if mode == "check" {
            printJSON(CheckOutput(available: false, reason: fallback))
        } else {
            printJSON(TranslateOutput(content: "", error: fallback))
        }
    }
}
`

var (
	appleBuildMu   sync.Mutex
	appleHelperBin string
)

// ensureAppleHelper 优先复用程序同目录预编译或已缓存的 Swift Helper；未编译时按需调用本机 swiftc 编译缓存。
func ensureAppleHelper(cacheDir string) (string, error) {
	appleBuildMu.Lock()
	defer appleBuildMu.Unlock()

	if appleHelperBin != "" {
		if info, err := os.Stat(appleHelperBin); err == nil && info.Size() > 0 {
			return appleHelperBin, nil
		}
	}

	// 1. 优先检查主程序同目录（打包发版时可预置）
	if exe, err := os.Executable(); err == nil {
		bundled := filepath.Join(filepath.Dir(exe), "anikino-apple-ai")
		if info, sErr := os.Stat(bundled); sErr == nil && info.Size() > 0 {
			appleHelperBin = bundled
			return bundled, nil
		}
	}

	if strings.TrimSpace(cacheDir) == "" {
		cacheDir = os.TempDir()
	}
	binDir := filepath.Join(cacheDir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return "", err
	}
	binPath := filepath.Join(binDir, "anikino-apple-ai-"+appleHelperVersion)
	if info, err := os.Stat(binPath); err == nil && info.Size() > 0 {
		appleHelperBin = binPath
		return binPath, nil
	}

	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		return "", errors.New("未检测到 Swift 工具链（请安装 Xcode Command Line Tools 或切换为 OpenAI 兼容 API）")
	}

	srcPath := filepath.Join(binDir, "anikino-apple-ai-"+appleHelperVersion+".swift")
	if err := os.WriteFile(srcPath, []byte(appleHelperSwiftSrc), 0o600); err != nil {
		return "", err
	}
	defer os.Remove(srcPath)

	tmpBin := binPath + ".tmp"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, swiftc, "-O", "-parse-as-library", srcPath, "-o", tmpBin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmpBin)
		return "", fmt.Errorf("初始化 macOS 端侧模型桥接失败：%s", strings.TrimSpace(stderr.String()))
	}
	if err := os.Rename(tmpBin, binPath); err != nil {
		_ = os.Remove(tmpBin)
		return "", err
	}
	appleHelperBin = binPath
	return binPath, nil
}

// CheckAISubtitleCapability 检测当前 macOS 设备对 Apple 端侧基础模型的支持与可用状态。
func CheckAISubtitleCapability(cacheDir string) model.AISubtitleCapability {
	out := model.AISubtitleCapability{
		Platform:       "darwin",
		AppleSupported: true,
	}
	bin, err := ensureAppleHelper(cacheDir)
	if err != nil {
		out.AppleAvailable = false
		out.AppleReason = err.Error()
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "check")
	raw, err := cmd.Output()
	if err != nil {
		out.AppleAvailable = false
		out.AppleReason = "检测 macOS 系统端侧模型状态失败"
		return out
	}
	var res struct {
		Available bool   `json:"available"`
		Reason    string `json:"reason"`
	}
	if json.Unmarshal(bytes.TrimSpace(raw), &res) != nil {
		out.AppleAvailable = false
		out.AppleReason = "解析 macOS 系统端侧模型状态失败"
		return out
	}
	out.AppleAvailable = res.Available
	out.AppleReason = res.Reason
	return out
}

func translateWithAppleAI(ctx context.Context, cacheDir, targetLang string, lines []string) ([]string, error) {
	bin, err := ensureAppleHelper(cacheDir)
	if err != nil {
		return nil, err
	}
	sysPrompt, userPrompt := buildNumberedPrompt(targetLang, lines)
	reqBody, err := json.Marshal(map[string]string{
		"instructions": sysPrompt,
		"prompt":       userPrompt,
	})
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, bin, "translate")
	cmd.Stdin = bytes.NewReader(reqBody)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("Apple 端侧模型执行失败：%w %s", err, strings.TrimSpace(stderr.String()))
	}

	var res struct {
		Content string `json:"content"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &res); err != nil {
		return nil, fmt.Errorf("解析 Apple 端侧模型输出失败：%w", err)
	}
	if strings.TrimSpace(res.Error) != "" {
		return nil, errors.New(res.Error)
	}
	return parseNumberedResponse(res.Content, lines), nil
}
