package netproxy

import (
	"strconv"
	"strings"
)

// ParseContentRange 解析带已知总长度的字节范围，校验区间位于资源内。
func ParseContentRange(header string) (start, end, total int64, ok bool) {
	unit, span, hasUnit := strings.Cut(strings.TrimSpace(header), " ")
	interval, size, hasSize := strings.Cut(span, "/")
	first, last, hasEnd := strings.Cut(interval, "-")
	if !hasUnit || !hasSize || !hasEnd || !strings.EqualFold(unit, "bytes") {
		return 0, 0, 0, false
	}
	start, startErr := strconv.ParseInt(strings.TrimSpace(first), 10, 64)
	end, endErr := strconv.ParseInt(strings.TrimSpace(last), 10, 64)
	total, totalErr := strconv.ParseInt(strings.TrimSpace(size), 10, 64)
	if startErr != nil || endErr != nil || totalErr != nil || start < 0 || end < start || total <= end {
		return 0, 0, 0, false
	}
	return start, end, total, true
}
