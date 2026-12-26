package subtitle

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/siongui/gojianfan"
)

// 限制远程字幕下载大小，避免超大响应占用过多内存。
const maxRemoteSubtitleBytes = 10 << 20

// ConvertFileToSimplified 读取本地或 HTTP(S) 外挂字幕（.ass/.ssa/.srt/.vtt），将繁体中文转换为简体中文并写入缓存目录。
func ConvertFileToSimplified(srcPathOrURL, cacheDir string) (string, error) {
	src := strings.TrimSpace(srcPathOrURL)
	if src == "" {
		return "", errors.New("当前未选中外挂字幕，内封字幕不支持直接改写文件")
	}

	var (
		raw []byte
		err error
		ext string
	)
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		client := &http.Client{Timeout: 15 * time.Second}
		resp, reqErr := client.Get(src)
		if reqErr != nil {
			return "", fmt.Errorf("下载外挂字幕失败：%w", reqErr)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return "", fmt.Errorf("下载外挂字幕失败（HTTP %d）", resp.StatusCode)
		}
		// 多读一个字节区分恰好达到上限和被截断的响应，禁止挂载不完整字幕。
		raw, err = io.ReadAll(io.LimitReader(resp.Body, maxRemoteSubtitleBytes+1))
		if len(raw) > maxRemoteSubtitleBytes {
			return "", fmt.Errorf("远程字幕超过 %d MiB，已停止转换，请下载到本地后再转换", maxRemoteSubtitleBytes>>20)
		}
		ext = filepath.Ext(strings.Split(src, "?")[0])
	} else {
		raw, err = os.ReadFile(src)
		ext = filepath.Ext(src)
	}
	if err != nil {
		return "", fmt.Errorf("读取字幕失败：%w", err)
	}
	if ext == "" {
		ext = ".ass"
	}

	converted := TraditionalToSimplified(string(raw))
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return "", err
	}
	sum := sha1.Sum([]byte(src))
	outPath := filepath.Join(cacheDir, hex.EncodeToString(sum[:8])+".sc"+strings.ToLower(ext))
	if err := os.WriteFile(outPath, []byte(converted), 0o600); err != nil {
		return "", err
	}
	return outPath, nil
}

// twVariantReplacer 补齐 gojianfan 未覆盖的常见台湾正体异体字（如 裡->里、為->为、眾->众、啟->启 等）。
var twVariantReplacer = strings.NewReplacer(
	"裡", "里",
	"為", "为",
	"眾", "众",
	"啟", "启",
	"臺", "台",
	"衛", "卫",
	"卻", "却",
	"敘", "叙",
	"溫", "温",
	"煙", "烟",
	"著", "着",
	"麼", "么",
)

// TraditionalToSimplified 使用纯 Go 无 GPL 依赖的 gojianfan（Unlicense）将繁体中文转换为简体中文。
func TraditionalToSimplified(input string) string {
	if input == "" {
		return ""
	}
	return gojianfan.T2S(twVariantReplacer.Replace(input))
}
