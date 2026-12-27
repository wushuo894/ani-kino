package plugin

import (
	"strconv"
	"strings"
)

// CompareVersion 对比两个语义化版本号（如 1.2.3 与 1.10.0，自动忽略 v 前缀与预发布后缀）。
// 返回 -1 表示 a < b，0 表示相等，1 表示 a > b。
func CompareVersion(a, b string) int {
	pa := parseVersionParts(a)
	pb := parseVersionParts(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

// IsCompatible 判断当前宿主版本是否满足插件要求的最低版本（dev / 空版本默认视为兼容）。
func IsCompatible(appVersion, minVersion string) bool {
	minV := strings.TrimSpace(minVersion)
	if minV == "" {
		return true
	}
	appV := strings.TrimSpace(appVersion)
	if appV == "" || strings.EqualFold(appV, "dev") {
		return true
	}
	return CompareVersion(appV, minV) >= 0
}

func parseVersionParts(raw string) []int {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return []int{0}
	}
	segs := strings.Split(s, ".")
	out := make([]int, 0, len(segs))
	for _, seg := range segs {
		n, err := strconv.Atoi(strings.TrimSpace(seg))
		if err != nil {
			n = 0
		}
		out = append(out, n)
	}
	return out
}
