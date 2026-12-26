//go:build windows

package computer

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

var (
	kernel         = windows.NewLazySystemDLL("kernel32.dll")
	memoryStatus   = kernel.NewProc("GlobalMemoryStatusEx")
	systemTimes    = kernel.NewProc("GetSystemTimes")
	processorsInfo = kernel.NewProc("GetLogicalProcessorInformationEx")
	displayDevices = windows.NewLazySystemDLL("user32.dll").NewProc("EnumDisplayDevicesW")
)

func look(context.Context) protocol.Computer {
	return protocol.Computer{
		System: system(), CPU: value(`HARDWARE\DESCRIPTION\System\CentralProcessor\0`, "ProcessorNameString"), Cores: cores(), Graphics: graphics(),
	}
}

func value(key, name string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, _ := k.GetStringValue(name)
	return s
}

// system gives "Windows 11". The registry still calls that one Windows 10, so the number of the build counts. A server has its year only there.
func system() string {
	v := windows.RtlGetVersion()
	const workstation = 1 // VER_NT_WORKSTATION
	if v.ProductType != workstation {
		name := strings.Fields(value(`SOFTWARE\Microsoft\Windows NT\CurrentVersion`, "ProductName"))
		if len(name) < 3 {
			return "Windows Server"
		}
		return strings.Join(name[:3], " ")
	}
	if v.BuildNumber >= 22000 {
		return "Windows 11"
	}
	return "Windows 10"
}

// cores counts those of the processor, each of which can be two for programs. Every entry says how long it is, and there is one for each core.
func cores() int {
	const relationProcessorCore = 0
	var size uint32
	processorsInfo.Call(relationProcessorCore, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 || size > 1<<20 {
		return runtime.NumCPU()
	}
	all := make([]byte, size)
	if ok, _, _ := processorsInfo.Call(relationProcessorCore, uintptr(unsafe.Pointer(&all[0])), uintptr(unsafe.Pointer(&size))); ok == 0 {
		return runtime.NumCPU()
	}
	n := 0
	for at := all[:min(int(size), len(all))]; len(at) >= 8; n++ {
		long := *(*uint32)(unsafe.Pointer(&at[4]))
		if long < 8 || int(long) > len(at) {
			break
		}
		at = at[long:]
	}
	if n == 0 {
		return runtime.NumCPU()
	}
	return n
}

func memory() (total, used int64, err error) {
	var s struct { // MEMORYSTATUSEX
		length, load                                                                     uint32
		total, free, totalFile, freeFile, totalVirtual, freeVirtual, freeExtendedVirtual uint64
	}
	s.length = uint32(unsafe.Sizeof(s))
	if ok, _, err := memoryStatus.Call(uintptr(unsafe.Pointer(&s))); ok == 0 {
		return 0, 0, err
	}
	if s.total == 0 || s.free > s.total {
		return 0, 0, errors.New("the system doesn't say how much memory is in use")
	}
	return int64(s.total), int64(s.total - s.free), nil
}

func disk(folder string) (total, used int64, err error) {
	at, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return 0, 0, err
	}
	var mine, all, free uint64
	if err := windows.GetDiskFreeSpaceEx(at, &mine, &all, &free); err != nil {
		return 0, 0, err
	}
	if free > all { // with a limit for this person, all is only what they can have
		free = min(mine, all)
	}
	return int64(all), int64(all - free), nil
}

func busy(ctx context.Context, over time.Duration) (float64, error) {
	return between(ctx, over, func() (counted, error) {
		var idle, system, user windows.Filetime // and the time of the system has that of idle in it
		if ok, _, err := systemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&system)), uintptr(unsafe.Pointer(&user))); ok == 0 {
			return counted{}, err
		}
		all := ticks(system) + ticks(user)
		if ticks(idle) > all {
			return counted{}, errors.New("the system doesn't say what its processors do")
		}
		return counted{busy: all - ticks(idle), all: all}, nil
	})
}

func ticks(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }

// graphics gives the cards that are in the computer now. There is one entry for each screen that a card can have, and all of a card have the same key but for
// its last part.
func graphics() (list []protocol.Graphics) {
	seen := map[string]bool{}
	for i := range 64 {
		var d struct { // DISPLAY_DEVICEW
			size  uint32
			name  [32]uint16
			about [128]uint16
			flags uint32
			id    [128]uint16
			key   [128]uint16
		}
		d.size = uint32(unsafe.Sizeof(d))
		if ok, _, _ := displayDevices.Call(0, uintptr(i), uintptr(unsafe.Pointer(&d)), 0); ok == 0 {
			break
		}
		key, ok := cutFold(windows.UTF16ToString(d.key[:]), `\Registry\Machine\`)
		maker := makerOf(windows.UTF16ToString(d.id[:]))
		if !ok || maker == "" || seen[key[:max(0, strings.LastIndex(key, `\`))]] {
			continue
		}
		seen[key[:max(0, strings.LastIndex(key, `\`))]] = true
		one := protocol.Graphics{Name: card(maker, windows.UTF16ToString(d.about[:]))}
		if k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE); err == nil {
			if n, _, err := k.GetIntegerValue("HardwareInformation.qwMemorySize"); err == nil && n < 1<<50 {
				one.Memory = int64(n)
			}
			k.Close()
		}
		list = append(list, one)
	}
	return list
}
