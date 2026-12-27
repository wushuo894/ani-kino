package netproxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
)

// HTTPStatusError 保留服务端状态码，供下载重试和线路回退区分业务错误。
type HTTPStatusError struct {
	Code    int
	Message string
}

func (e HTTPStatusError) Error() string { return e.Message }

// DiagnosticError 返回适合写入日志的错误类别，避免输出包含地址、路径或凭据的原始消息。
func DiagnosticError(err error) string {
	var status HTTPStatusError
	var networkError net.Error
	var certError *tls.CertificateVerificationError
	switch {
	case err == nil:
		return "none"
	case errors.As(err, &status):
		return fmt.Sprintf("http_%d", status.Code)
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkError) && networkError.Timeout():
		return "timeout"
	case errors.As(err, &certError):
		return "tls_certificate"
	case errors.Is(err, os.ErrPermission):
		return "permission"
	case errors.Is(err, os.ErrNotExist):
		return "not_found"
	case IsConnectionFailure(err):
		return "network"
	default:
		return "other"
	}
}

// IsConnectionFailure 只对网络异常和上游服务故障换线。
func IsConnectionFailure(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var status HTTPStatusError
	if errors.As(err, &status) {
		return status.Code >= http.StatusInternalServerError ||
			status.Code == http.StatusRequestTimeout || status.Code == http.StatusTooManyRequests
	}
	// url.Error 也包装重定向策略等错误，展开后只识别实际的网络错误。
	var certError *tls.CertificateVerificationError
	if errors.As(err, &certError) {
		return true
	}
	var networkError net.Error
	for current := err; current != nil; current = errors.Unwrap(current) {
		if _, ok := current.(*net.OpError); ok {
			return true
		}
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout())
}
