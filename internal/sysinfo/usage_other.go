//go:build !windows

package sysinfo

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// UsageSnapshot 表示当前主机的实时 CPU 与 GPU 占用百分比（-1 表示当前平台或环境不可获取）。
type UsageSnapshot struct {
	CPUPercent float64
	GPUPercent float64
}

var (
	usageMu       sync.Mutex
	lastSampleAt  time.Time
	lastSampleVal UsageSnapshot
	prevLinuxIdle uint64
	prevLinuxTot  uint64
)

var (
	reMacIdle = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)%\s+idle`)
	reMacGPU  = regexp.MustCompile(`"Device Utilization %"=([0-9]+)`)
)

// SampleUsage 按需采样当前主机的 CPU 与 GPU 占用率（内置 1.5 秒节流缓存，零 CGO）。
func SampleUsage() UsageSnapshot {
	usageMu.Lock()
	if !lastSampleAt.IsZero() && time.Since(lastSampleAt) < 1500*time.Millisecond {
		val := lastSampleVal
		usageMu.Unlock()
		return val
	}
	usageMu.Unlock()

	snap := UsageSnapshot{CPUPercent: -1, GPUPercent: -1}
	switch runtime.GOOS {
	case "darwin":
		snap.CPUPercent = sampleMacCPU()
		snap.GPUPercent = sampleMacGPU()
	case "linux":
		snap.CPUPercent = sampleLinuxCPU()
		snap.GPUPercent = sampleLinuxGPU()
	}

	usageMu.Lock()
	lastSampleAt = time.Now()
	lastSampleVal = snap
	usageMu.Unlock()
	return snap
}

func sampleMacCPU() float64 {
	out, err := runCommandWithTimeout("top", "-l", "1", "-n", "0", "-s", "0")
	if err != nil {
		return -1
	}
	if m := reMacIdle.FindSubmatch(out); len(m) == 2 {
		if idle, pErr := strconv.ParseFloat(string(m[1]), 64); pErr == nil {
			used := 100.0 - idle
			if used < 0 {
				used = 0
			} else if used > 100 {
				used = 100
			}
			return used
		}
	}
	return -1
}

func sampleMacGPU() float64 {
	out, err := runCommandWithTimeout("ioreg", "-r", "-d", "1", "-w", "0", "-c", "IOAccelerator")
	if err != nil {
		return -1
	}
	matches := reMacGPU.FindAllSubmatch(out, -1)
	if len(matches) == 0 {
		return -1
	}
	maxVal := -1.0
	for _, m := range matches {
		if len(m) == 2 {
			if v, pErr := strconv.ParseFloat(string(m[1]), 64); pErr == nil && v > maxVal {
				maxVal = v
			}
		}
	}
	return maxVal
}

func readLinuxProcStat() (idle, total uint64, ok bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return 0, 0, false
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	var vals []uint64
	for _, s := range fields[1:] {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			break
		}
		vals = append(vals, v)
		total += v
	}
	if len(vals) < 4 {
		return 0, 0, false
	}
	idle = vals[3]
	if len(vals) > 4 {
		idle += vals[4] // iowait
	}
	return idle, total, true
}

func sampleLinuxCPU() float64 {
	idle, total, ok := readLinuxProcStat()
	if !ok {
		return -1
	}
	usageMu.Lock()
	pIdle, pTot := prevLinuxIdle, prevLinuxTot
	prevLinuxIdle, prevLinuxTot = idle, total
	usageMu.Unlock()

	if pTot == 0 || total <= pTot {
		// 首次采样间隔 120ms 再读一次以立刻获得有效值
		time.Sleep(120 * time.Millisecond)
		idle2, total2, ok2 := readLinuxProcStat()
		if !ok2 || total2 <= total {
			return -1
		}
		usageMu.Lock()
		prevLinuxIdle, prevLinuxTot = idle2, total2
		usageMu.Unlock()
		pIdle, pTot = idle, total
		idle, total = idle2, total2
	}
	dTot := total - pTot
	dIdle := idle - pIdle
	if dTot == 0 {
		return 0
	}
	used := float64(dTot-dIdle) * 100.0 / float64(dTot)
	if used < 0 {
		return 0
	}
	if used > 100 {
		return 100
	}
	return used
}

func sampleLinuxGPU() float64 {
	// 1. 优先读取 AMD / Intel 原生 DRM sysfs（纯文件读取，零子进程开销）
	if paths, err := filepath.Glob("/sys/class/drm/card*/device/gpu_busy_percent"); err == nil && len(paths) > 0 {
		maxVal := -1.0
		for _, p := range paths {
			if raw, rErr := os.ReadFile(p); rErr == nil {
				if v, pErr := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64); pErr == nil && v > maxVal {
					maxVal = v
				}
			}
		}
		if maxVal >= 0 {
			return maxVal
		}
	}
	// 2. 兜底查询 NVIDIA 显卡利用率
	if out, err := runCommandWithTimeout("nvidia-smi", "--query-gpu=utilization.gpu", "--format=csv,noheader,nounits"); err == nil {
		maxVal := -1.0
		sc := bufio.NewScanner(strings.NewReader(string(out)))
		for sc.Scan() {
			if v, pErr := strconv.ParseFloat(strings.TrimSpace(sc.Text()), 64); pErr == nil && v > maxVal {
				maxVal = v
			}
		}
		if maxVal >= 0 {
			return maxVal
		}
	}
	return -1
}
