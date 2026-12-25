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
	"sync"
	"time"

	"github.com/longbridgeapp/opencc"
)

var (
	ccOnce sync.Once
	ccInst *opencc.OpenCC
)

func getOpenCC() *opencc.OpenCC {
	ccOnce.Do(func() {
		// 使用标准 t2s（繁体 -> 简体），避免词汇替换误伤动漫字幕台词
		inst, _ := opencc.New("t2s")
		ccInst = inst
	})
	return ccInst
}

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
		raw, err = io.ReadAll(io.LimitReader(resp.Body, 10<<20))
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

// TraditionalToSimplified 使用纯 Go OpenCC（tw2sp）将繁体中文精准转换为大陆简体中文。
func TraditionalToSimplified(input string) string {
	if input == "" {
		return ""
	}
	inst := getOpenCC()
	if inst == nil {
		return input
	}
	out, err := inst.Convert(input)
	if err != nil {
		return input
	}
	return out
}
