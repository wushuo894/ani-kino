//go:build windows

package sysinfo

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

type rtlOSVersionInfoW struct {
	OSVersionInfoSize uint32
	MajorVersion      uint32
	MinorVersion      uint32
	BuildNumber       uint32
	PlatformId        uint32
	CSDVersion        [128]uint16
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type displayDeviceW struct {
	Cb           uint32
	DeviceName   [32]uint16
	DeviceString [128]uint16
	StateFlags   uint32
	DeviceID     [128]uint16
	DeviceKey    [128]uint16
}

// HardwareInfo 封装当前主机的操作系统版本、CPU、显卡与物理内存信息。
type HardwareInfo struct {
	Platform string
	Model    string
	CPU      string
	GPU      string
	Memory   string
}

func readWindowsVersion() (rtlOSVersionInfoW, bool) {
	ntdll := syscall.NewLazyDLL("ntdll.dll")
	proc := ntdll.NewProc("RtlGetVersion")
	if proc.Find() != nil {
		return rtlOSVersionInfoW{}, false
	}
	var info rtlOSVersionInfoW
	info.OSVersionInfoSize = uint32(unsafe.Sizeof(info))
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&info)))
	return info, r == 0
}

// IsWindows11OrLater 通过 ntdll.RtlGetVersion 准确判断是否为 Windows 11 及以上（Build >= 22000），不受清单版本伪装影响。
func IsWindows11OrLater() bool {
	info, ok := readWindowsVersion()
	return ok && info.BuildNumber >= 22000
}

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

func detectWindowsMemory() string {
	k32 := syscall.NewLazyDLL("kernel32.dll")
	proc := k32.NewProc("GlobalMemoryStatusEx")
	if proc.Find() != nil {
		return ""
	}
	var st memoryStatusEx
	st.Length = uint32(unsafe.Sizeof(st))
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&st)))
	if r == 0 {
		return ""
	}
	return formatMemoryGB(st.TotalPhys)
}

func detectWindowsCPU() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err == nil {
		defer k.Close()
		if name, _, rErr := k.GetStringValue("ProcessorNameString"); rErr == nil {
			if brand := strings.TrimSpace(name); brand != "" {
				return fmt.Sprintf("%s (%d 核)", brand, runtime.NumCPU())
			}
		}
	}
	return fmt.Sprintf("%s (%d 核)", runtime.GOARCH, runtime.NumCPU())
}

func detectWindowsGPUs() string {
	u32 := syscall.NewLazyDLL("user32.dll")
	proc := u32.NewProc("EnumDisplayDevicesW")
	if proc.Find() != nil {
		return ""
	}
	var gpus []string
	seen := make(map[string]bool)
	for i := uint32(0); i < 16; i++ {
		var dev displayDeviceW
		dev.Cb = uint32(unsafe.Sizeof(dev))
		r, _, _ := proc.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dev)), 0)
		if r == 0 {
			break
		}
		name := strings.TrimSpace(syscall.UTF16ToString(dev.DeviceString[:]))
		if name == "" || strings.EqualFold(name, "Microsoft Basic Render Driver") {
			continue
		}
		key := strings.ToLower(name)
		if !seen[key] {
			seen[key] = true
			gpus = append(gpus, name)
		}
	}
	return strings.Join(gpus, " / ")
}

var (
	sysInfoOnce sync.Once
	sysInfoVal  HardwareInfo
)

// Detect 一次性通过 Win32 原生 API 与注册表探测系统版本、CPU、显卡与内存（零子进程、零 CGO）。
func Detect() HardwareInfo {
	sysInfoOnce.Do(func() {
		info := HardwareInfo{
			CPU:    detectWindowsCPU(),
			GPU:    detectWindowsGPUs(),
			Memory: detectWindowsMemory(),
		}
		if ver, ok := readWindowsVersion(); ok {
			name := fmt.Sprintf("Windows %d.%d", ver.MajorVersion, ver.MinorVersion)
			if ver.MajorVersion == 10 {
				if ver.BuildNumber >= 22000 {
					name = "Windows 11"
				} else {
					name = "Windows 10"
				}
			}
			info.Platform = fmt.Sprintf("%s Build %d (%s)", name, ver.BuildNumber, runtime.GOARCH)
		} else {
			info.Platform = fmt.Sprintf("Windows (%s)", runtime.GOARCH)
		}
		sysInfoVal = info
	})
	return sysInfoVal
}
