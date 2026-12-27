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

const appleHelperVersion = "v4"

// appleHelperSwiftSrc 是轻量级 macOS 端侧翻译桥接源码：
// 同时封装 Apple FoundationModels（端侧大模型）与 Translation 框架（macOS 15+ 离线机翻，不受地区/Apple ID 限制），保持主程序零 CGO。
const appleHelperSwiftSrc = `
import Foundation
import NaturalLanguage
#if canImport(FoundationModels)
import FoundationModels
#endif
#if canImport(Translation)
import Translation
#endif

struct CheckOutput: Codable {
    let available: Bool
    let reason: String
    let translateSupported: Bool
    let translateHint: String
}

struct LLMInput: Codable {
    let instructions: String
    let prompt: String
}

struct LLMOutput: Codable {
    let content: String
    let error: String?
}

struct OfflineTranslateInput: Codable {
    let targetLang: String
    let lines: [String]
}

struct OfflineTranslateOutput: Codable {
    let lines: [String]
    let error: String?
}

func printJSON<T: Encodable>(_ value: T) {
    let encoder = JSONEncoder()
    if let data = try? encoder.encode(value), let str = String(data: data, encoding: .utf8) {
        print(str)
    }
}

func mapTargetLangCode(_ label: String) -> String {
    let s = label.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if s.contains("繁") || s.contains("hant") || s.contains("tw") || s.contains("hk") {
        return "zh-Hant"
    }
    if s.contains("en") || s.contains("英") {
        return "en"
    }
    if s.contains("ja") || s.contains("日") {
        return "ja"
    }
    return "zh-Hans"
}

func displayLangName(_ code: String) -> String {
    let c = code.lowercased()
    if c.hasPrefix("ja") { return "日语" }
    if c.hasPrefix("en") { return "英语" }
    if c.hasPrefix("ko") { return "韩语" }
    if c.hasPrefix("zh-hant") { return "繁体中文" }
    if c.hasPrefix("zh") { return "简体中文" }
    return code
}

func detectSourceLang(_ lines: [String]) -> String {
    let sample = lines.prefix(30).joined(separator: " ")
    let recognizer = NLLanguageRecognizer()
    recognizer.processString(sample)
    if let lang = recognizer.dominantLanguage {
        let code = lang.rawValue
        if code == "und" || code.isEmpty {
            return "en"
        }
        return code
    }
    return "en"
}

@main
struct AniKinoAppleAIHelper {
    static func main() async {
        let mode = CommandLine.arguments.count > 1 ? CommandLine.arguments[1] : "check"

        if mode == "check" {
            var llmAvail = false
            var llmReason = "需要 macOS 26 及以上版本并支持 Apple Intelligence"
            #if canImport(FoundationModels)
            if #available(macOS 26.0, *) {
                switch SystemLanguageModel.default.availability {
                case .available:
                    llmAvail = true
                    llmReason = "Apple 端侧基础模型已就绪，免 Key 离线可用"
                case .unavailable(let reason):
                    switch reason {
                    case .deviceNotEligible:
                        llmReason = "当前设备、地区或 Apple ID 暂不符合 Apple Intelligence 资格（国行需使用中国大陆 Apple ID 并在系统设置开启）"
                    case .appleIntelligenceNotEnabled:
                        llmReason = "请在「系统设置 → Apple 智能与 Siri」中开启 Apple Intelligence"
                    case .modelNotReady:
                        llmReason = "系统端侧模型正在后台下载或准备中，请稍后再试"
                    @unknown default:
                        llmReason = "Apple 端侧模型暂不可用（\(reason)）"
                    }
                }
            }
            #endif

            var transSupported = false
            var transHint = "需要 macOS 15 及以上版本"
            #if canImport(Translation)
            if #available(macOS 15.0, *) {
                transSupported = true
                let avail = LanguageAvailability()
                let zh = Locale.Language(identifier: "zh-Hans")
                let jaSt = await avail.status(from: Locale.Language(identifier: "ja"), to: zh)
                let enSt = await avail.status(from: Locale.Language(identifier: "en"), to: zh)
                var ready: [String] = []
                if jaSt == .installed { ready.append("日→中") }
                if enSt == .installed { ready.append("英→中") }
                if !ready.isEmpty {
                    transHint = "macOS 系统离线翻译已就绪（已装语言包：\(ready.joined(separator: " / "))），不受地区与 Apple ID 限制"
                } else {
                    transHint = "免 Key 离线翻译（不受地区/Apple ID 限制）；使用前请在「系统设置 → 通用 → 语言与地区 → 翻译语言」下载日语或英语离线包"
                }
            }
            #endif

            printJSON(CheckOutput(
                available: llmAvail,
                reason: llmReason,
                translateSupported: transSupported,
                translateHint: transHint
            ))
            return
        }

        if mode == "translate-offline" {
            #if canImport(Translation)
            if #available(macOS 15.0, *) {
                let stdinData = FileHandle.standardInput.readDataToEndOfFile()
                guard let req = try? JSONDecoder().decode(OfflineTranslateInput.self, from: stdinData) else {
                    printJSON(OfflineTranslateOutput(lines: [], error: "无效的离线翻译载荷"))
                    return
                }
                if req.lines.isEmpty {
                    printJSON(OfflineTranslateOutput(lines: [], error: nil))
                    return
                }
                let srcCode = detectSourceLang(req.lines)
                let tgtCode = mapTargetLangCode(req.targetLang)
                if srcCode.lowercased() == tgtCode.lowercased() {
                    printJSON(OfflineTranslateOutput(lines: req.lines, error: nil))
                    return
                }
                let srcLang = Locale.Language(identifier: srcCode)
                let tgtLang = Locale.Language(identifier: tgtCode)
                let status = await LanguageAvailability().status(from: srcLang, to: tgtLang)
                switch status {
                case .installed:
                    do {
                        let session = TranslationSession(installedSource: srcLang, target: tgtLang)
                        var requests: [TranslationSession.Request] = []
                        requests.reserveCapacity(req.lines.count)
                        for (idx, text) in req.lines.enumerated() {
                            requests.append(TranslationSession.Request(sourceText: text, clientIdentifier: String(idx)))
                        }
                        let responses = try await session.translations(from: requests)
                        var results = req.lines
                        for resp in responses {
                            if let idStr = resp.clientIdentifier, let idx = Int(idStr), idx >= 0 && idx < results.count {
                                results[idx] = resp.targetText
                            }
                        }
                        printJSON(OfflineTranslateOutput(lines: results, error: nil))
                    } catch {
                        printJSON(OfflineTranslateOutput(lines: [], error: "Apple 离线翻译失败：\(error.localizedDescription)"))
                    }
                case .supported:
                    printJSON(OfflineTranslateOutput(
                        lines: [],
                        error: "尚未下载「\(displayLangName(srcCode)) → \(displayLangName(tgtCode))」离线语言包，请前往「系统设置 → 通用 → 语言与地区 → 翻译语言」下载后重试"
                    ))
                case .unsupported:
                    printJSON(OfflineTranslateOutput(
                        lines: [],
                        error: "系统离线翻译暂不支持「\(displayLangName(srcCode)) → \(displayLangName(tgtCode))」"
                    ))
                @unknown default:
                    printJSON(OfflineTranslateOutput(lines: [], error: "无法获取系统离线语言包状态"))
                }
                return
            }
            #endif
            printJSON(OfflineTranslateOutput(lines: [], error: "Apple 离线翻译需要 macOS 15 及以上版本"))
            return
        }

        // 默认 translate 模式：调用 Apple FoundationModels
        #if canImport(FoundationModels)
        if #available(macOS 26.0, *) {
            let model = SystemLanguageModel.default
            switch model.availability {
            case .available:
                let stdinData = FileHandle.standardInput.readDataToEndOfFile()
                guard let req = try? JSONDecoder().decode(LLMInput.self, from: stdinData) else {
                    printJSON(LLMOutput(content: "", error: "无效的翻译输入载荷"))
                    return
                }
                do {
                    let session = LanguageModelSession(instructions: req.instructions)
                    let resp = try await session.respond(to: req.prompt)
                    printJSON(LLMOutput(content: resp.content, error: nil))
                } catch {
                    printJSON(LLMOutput(content: "", error: "Apple 端侧模型推理失败：\(error.localizedDescription)"))
                }
                return
            case .unavailable(let reason):
                let msg: String
                switch reason {
                case .deviceNotEligible:
                    msg = "当前设备、地区或 Apple ID 暂不符合 Apple Intelligence 资格（可改用「Apple 离线翻译」或 OpenAI 兼容 API）"
                case .appleIntelligenceNotEnabled:
                    msg = "请在「系统设置 → Apple 智能与 Siri」中开启 Apple Intelligence"
                case .modelNotReady:
                    msg = "系统端侧模型正在后台下载或准备中，请稍后再试"
                @unknown default:
                    msg = "Apple 端侧模型暂不可用（\(reason)）"
                }
                printJSON(LLMOutput(content: "", error: msg))
                return
            }
        }
        #endif

        printJSON(LLMOutput(content: "", error: "需要 macOS 26 及以上版本并支持 Apple Intelligence"))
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
		return "", fmt.Errorf("初始化 macOS 端侧翻译桥接失败：%s", strings.TrimSpace(stderr.String()))
	}
	if err := os.Rename(tmpBin, binPath); err != nil {
		_ = os.Remove(tmpBin)
		return "", err
	}
	appleHelperBin = binPath
	return binPath, nil
}

// CheckAISubtitleCapability 检测当前 macOS 设备对 Apple 端侧大模型与系统离线翻译的支持状态。
func CheckAISubtitleCapability(cacheDir string) model.AISubtitleCapability {
	out := model.AISubtitleCapability{
		Platform:       "darwin",
		AppleSupported: true,
	}
	bin, err := ensureAppleHelper(cacheDir)
	if err != nil {
		out.AppleAvailable = false
		out.AppleReason = err.Error()
		out.AppleTranslateHint = err.Error()
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "check")
	raw, err := cmd.Output()
	if err != nil {
		out.AppleAvailable = false
		out.AppleReason = "检测 macOS 系统端侧能力失败"
		return out
	}
	var res struct {
		Available          bool   `json:"available"`
		Reason             string `json:"reason"`
		TranslateSupported bool   `json:"translateSupported"`
		TranslateHint      string `json:"translateHint"`
	}
	if json.Unmarshal(bytes.TrimSpace(raw), &res) != nil {
		out.AppleAvailable = false
		out.AppleReason = "解析 macOS 系统端侧状态失败"
		return out
	}
	out.AppleAvailable = res.Available
	out.AppleReason = res.Reason
	out.AppleTranslateSupported = res.TranslateSupported
	out.AppleTranslateHint = res.TranslateHint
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

func translateWithAppleOffline(ctx context.Context, cacheDir, targetLang string, lines []string) ([]string, error) {
	bin, err := ensureAppleHelper(cacheDir)
	if err != nil {
		return nil, err
	}
	reqBody, err := json.Marshal(map[string]any{
		"targetLang": targetLang,
		"lines":      lines,
	})
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, bin, "translate-offline")
	cmd.Stdin = bytes.NewReader(reqBody)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("Apple 系统离线翻译执行失败：%w %s", err, strings.TrimSpace(stderr.String()))
	}

	var res struct {
		Lines []string `json:"lines"`
		Error string   `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &res); err != nil {
		return nil, fmt.Errorf("解析 Apple 离线翻译输出失败：%w", err)
	}
	if strings.TrimSpace(res.Error) != "" {
		return nil, errors.New(res.Error)
	}
	return res.Lines, nil
}
