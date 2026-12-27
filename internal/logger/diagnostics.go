package logger

import (
	"bufio"
	"io"
	"regexp"
	"strings"
	"time"
)

var (
	diagnosticURL        = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^[:space:]"'<>]+`)
	diagnosticCredential = regexp.MustCompile(`(?i)\b(authorization|proxy-authorization|cookie|set-cookie|x-api-key|x-emby-token|x-plex-token|access[_-]?token|api[_-]?key|token|password)\b["']?[[:blank:]]*[:=].*`)
	diagnosticQuotedPath = regexp.MustCompile(`(?i)"(?:/|[a-z]:[/\\]|\\\\)[^"\r\n]*"|'(?:/|[a-z]:[/\\]|\\\\)[^'\r\n]*'`)
	diagnosticPath       = regexp.MustCompile(`(?i)(^|[[:blank:]=(\[])(?:/[[:alnum:]._%~-]|[a-z]:[/\\]|\\\\)[^"'\r\n]*`)
)

// IsDiagnosticLog 仅允许导出应用和 mpv 的当前日志及轮转备份。
func IsDiagnosticLog(name string) bool {
	for _, base := range []string{"anikino.log", "mpv.log"} {
		if name == base || name == base+".1" {
			return true
		}
		if suffix, ok := strings.CutPrefix(name, base+"."); ok {
			if _, err := time.Parse(logDateLayout, suffix); err == nil {
				return true
			}
		}
	}
	return false
}

// CopyDiagnosticLog 按行清理旧日志中常见的地址、认证字段和绝对路径，再写入诊断包。
// 非结构化日志可能含有无法按字段识别的内容，因此新日志仍应避免写入敏感值。
func CopyDiagnosticLog(dst io.Writer, src io.Reader) error {
	reader := bufio.NewReader(src)
	for {
		line, err := reader.ReadString('\n')
		if line != "" {
			line = diagnosticURL.ReplaceAllString(line, "[url]")
			line = diagnosticCredential.ReplaceAllString(line, "${1}=[redacted]")
			line = diagnosticQuotedPath.ReplaceAllString(line, "[path]")
			line = diagnosticPath.ReplaceAllString(line, "${1}[path]")
			if _, writeErr := io.WriteString(dst, line); writeErr != nil {
				return writeErr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
