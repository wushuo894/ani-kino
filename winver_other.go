//go:build !windows

package main

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

func runCommandWithTimeout(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

func isWindows11OrLater() bool {
	return false
}

type systemHardwareInfo struct {
	Platform string
	CPU      string
	GPU      string
	Memory   string
}

var (
	sysInfoOnce sync.Once
	sysInfoVal  systemHardwareInfo
)

func formatMemoryGB(bytes uint64) string {
	if bytes == 0 {
		return ""
	}
	gb := float64(bytes) / (1024 * 1024 * 1024)
	if gb >= 1 {
		rounded := math.Round(gb)
		if math.Abs(gb-rounded) < 0.15 {
			return fmt.Sprintf("%.0f GB", rounded)
		}
		return fmt.Sprintf("%.1f GB", gb)
	}
	return fmt.Sprintf("%d MB", bytes/(1024*1024))
}

func appendUniqueStr(dst []string, s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return dst
	}
	for _, existing := range dst {
		if strings.EqualFold(existing, s) {
			return dst
		}
	}
	return append(dst, s)
}

// detectSystemInfo 一次性探测并缓存当前主机的系统版本、CPU、显卡与内存信息（零 CGO）。
func detectSystemInfo() systemHardwareInfo {
	sysInfoOnce.Do(func() {
		info := systemHardwareInfo{}
		switch runtime.GOOS {
		case "darwin":
			// 1. macOS 版本与架构
			if out, err := runCommandWithTimeout("sw_vers", "-productVersion"); err == nil {
				if ver := strings.TrimSpace(string(out)); ver != "" {
					info.Platform = fmt.Sprintf("macOS %s (%s)", ver, runtime.GOARCH)
				}
			}
			if info.Platform == "" {
				info.Platform = fmt.Sprintf("macOS (%s)", runtime.GOARCH)
			}
			// 2. CPU 型号与核心数
			if out, err := runCommandWithTimeout("sysctl", "-n", "machdep.cpu.brand_string"); err == nil {
				if brand := strings.TrimSpace(string(out)); brand != "" {
					info.CPU = fmt.Sprintf("%s (%d 核)", brand, runtime.NumCPU())
				}
			}
			if info.CPU == "" {
				info.CPU = fmt.Sprintf("%s (%d 核)", runtime.GOARCH, runtime.NumCPU())
			}
			// 3. 物理内存
			if out, err := runCommandWithTimeout("sysctl", "-n", "hw.memsize"); err == nil {
				if bytes, pErr := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64); pErr == nil {
					info.Memory = formatMemoryGB(bytes)
				}
			}
			// 4. 显卡型号
			if out, err := runCommandWithTimeout("system_profiler", "SPDisplaysDataType"); err == nil {
				var gpus []string
				sc := bufio.NewScanner(strings.NewReader(string(out)))
				for sc.Scan() {
					line := strings.TrimSpace(sc.Text())
					if strings.HasPrefix(line, "Chipset Model:") {
						gpus = appendUniqueStr(gpus, strings.TrimPrefix(line, "Chipset Model:"))
					}
				}
				info.GPU = strings.Join(gpus, " / ")
			}

		case "linux":
			// 1. 发行版与架构
			if f, err := os.Open("/etc/os-release"); err == nil {
				sc := bufio.NewScanner(f)
				for sc.Scan() {
					line := strings.TrimSpace(sc.Text())
					if strings.HasPrefix(line, "PRETTY_NAME=") {
						name := strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"'`)
						if name != "" {
							info.Platform = fmt.Sprintf("%s (%s)", name, runtime.GOARCH)
							break
						}
					}
				}
				_ = f.Close()
			}
			if info.Platform == "" {
				info.Platform = fmt.Sprintf("Linux (%s)", runtime.GOARCH)
			}
			// 2. CPU 型号与核心数
			if f, err := os.Open("/proc/cpuinfo"); err == nil {
				sc := bufio.NewScanner(f)
				for sc.Scan() {
					line := sc.Text()
					if strings.HasPrefix(line, "model name") || strings.HasPrefix(line, "Model") {
						if idx := strings.IndexByte(line, ':'); idx > 0 {
							if brand := strings.TrimSpace(line[idx+1:]); brand != "" {
								info.CPU = fmt.Sprintf("%s (%d 核)", brand, runtime.NumCPU())
								break
							}
						}
					}
				}
				_ = f.Close()
			}
			if info.CPU == "" {
				info.CPU = fmt.Sprintf("%s (%d 核)", runtime.GOARCH, runtime.NumCPU())
			}
			// 3. 物理内存
			if f, err := os.Open("/proc/meminfo"); err == nil {
				sc := bufio.NewScanner(f)
				for sc.Scan() {
					line := sc.Text()
					if strings.HasPrefix(line, "MemTotal:") {
						fields := strings.Fields(line)
						if len(fields) >= 2 {
							if kb, pErr := strconv.ParseUint(fields[1], 10, 64); pErr == nil {
								info.Memory = formatMemoryGB(kb * 1024)
								break
							}
						}
					}
				}
				_ = f.Close()
			}
			// 4. 显卡型号
			if out, err := runCommandWithTimeout("lspci"); err == nil {
				var gpus []string
				sc := bufio.NewScanner(strings.NewReader(string(out)))
				for sc.Scan() {
					line := sc.Text()
					if strings.Contains(line, "VGA compatible controller:") ||
						strings.Contains(line, "3D controller:") ||
						strings.Contains(line, "Display controller:") {
						if idx := strings.Index(line, "controller:"); idx > 0 {
							gpus = appendUniqueStr(gpus, line[idx+len("controller:"):])
						}
					}
				}
				info.GPU = strings.Join(gpus, " / ")
			}

		default:
			info.Platform = fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH)
			info.CPU = fmt.Sprintf("%s (%d 核)", runtime.GOARCH, runtime.NumCPU())
		}
		sysInfoVal = info
	})
	return sysInfoVal
}
