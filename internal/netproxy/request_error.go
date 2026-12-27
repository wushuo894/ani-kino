package netproxy

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
)

// HTTPStatusError 保留服务端状态码，供下载重试和线路回退区分业务错误。
type HTTPStatusError struct {
	Code    int
	Message string
}

func (e HTTPStatusError) Error() string { return e.Message }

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
