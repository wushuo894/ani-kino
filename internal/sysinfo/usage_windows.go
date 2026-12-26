//go:build windows

package sysinfo

import (
	"bufio"
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// UsageSnapshot 表示当前主机的实时 CPU 与 GPU 占用百分比（-1 表示当前环境不可获取）。
type UsageSnapshot struct {
	CPUPercent float64
	GPUPercent float64
}

type winFileTime struct {
	LowDateTime  uint32
	HighDateTime uint32
}

func (ft winFileTime) uint64() uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

var (
	usageMu     sync.Mutex
	lastSample  time.Time
	lastSnap    UsageSnapshot
	prevWinIdle uint64
	prevWinTot  uint64
)

// SampleUsage 按需采样当前 Windows 主机的 CPU（Win32 GetSystemTimes）与 GPU 利用率（零 CGO）。
func SampleUsage() UsageSnapshot {
	usageMu.Lock()
	if !lastSample.IsZero() && time.Since(lastSample) < 1500*time.Millisecond {
		val := lastSnap
		usageMu.Unlock()
		return val
	}
	usageMu.Unlock()

	snap := UsageSnapshot{
		CPUPercent: sampleWindowsCPU(),
		GPUPercent: sampleWindowsGPU(),
	}
	usageMu.Lock()
	lastSample = time.Now()
	lastSnap = snap
	usageMu.Unlock()
	return snap
}

func readWinSystemTimes() (idle, total uint64, ok bool) {
	k32 := syscall.NewLazyDLL("kernel32.dll")
	proc := k32.NewProc("GetSystemTimes")
	if proc.Find() != nil {
		return 0, 0, false
	}
	var ftIdle, ftKernel, ftUser winFileTime
	r, _, _ := proc.Call(
		uintptr(unsafe.Pointer(&ftIdle)),
		uintptr(unsafe.Pointer(&ftKernel)),
		uintptr(unsafe.Pointer(&ftUser)),
	)
	if r == 0 {
		return 0, 0, false
	}
	return ftIdle.uint64(), ftKernel.uint64() + ftUser.uint64(), true
}

func sampleWindowsCPU() float64 {
	idle, total, ok := readWinSystemTimes()
	if !ok {
		return -1
	}
	usageMu.Lock()
	pIdle, pTot := prevWinIdle, prevWinTot
	prevWinIdle, prevWinTot = idle, total
	usageMu.Unlock()

	if pTot == 0 || total <= pTot {
		time.Sleep(120 * time.Millisecond)
		idle2, total2, ok2 := readWinSystemTimes()
		if !ok2 || total2 <= total {
			return -1
		}
		usageMu.Lock()
		prevWinIdle, prevWinTot = idle2, total2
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

func runHiddenCommand(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Output()
}

func sampleWindowsGPU() float64 {
	// 1. NVIDIA 显卡优先用 nvidia-smi（极速且精准）
	if out, err := runHiddenCommand("nvidia-smi", "--query-gpu=utilization.gpu", "--format=csv,noheader,nounits"); err == nil {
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
	// 2. 通用兜底（Intel / AMD / NVIDIA）：通过 Windows 性能计数器汇总 GPU Engine 利用率
	if out, err := runHiddenCommand(
		"powershell", "-NoProfile", "-NonInteractive", "-Command",
		`(Get-Counter '\GPU Engine(*)\Utilization Percentage' -ErrorAction SilentlyContinue).CounterSamples | Measure-Object CookedValue -Sum | Select-Object -ExpandProperty Sum`,
	); err == nil {
		if v, pErr := strconv.ParseFloat(strings.TrimSpace(string(out)), 64); pErr == nil {
			if v < 0 {
				v = 0
			} else if v > 100 {
				v = 100
			}
			return v
		}
	}
	return -1
}
