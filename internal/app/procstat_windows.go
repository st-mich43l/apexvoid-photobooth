//go:build windows

package app

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetProcessHandleCount = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")
	procGetProcessMemoryInfo  = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
)

// processHandles is the number of OS handles held by this process; a count that
// keeps growing across repeated sessions points at a leaked camera/SDK handle.
func processHandles() int {
	var n uint32
	h, err := windows.GetCurrentProcess()
	if err != nil {
		return 0
	}
	if r, _, _ := procGetProcessHandleCount.Call(uintptr(h), uintptr(unsafe.Pointer(&n))); r == 0 {
		return 0
	}
	return int(n)
}

// processUsage is the CPU time spent by this process and its working set, now
// and at its highest. ok is false where the platform does not say.
func processUsage() (cpu time.Duration, workingSet, peak uint64, ok bool) {
	var m struct {
		cb, pageFaults                                                 uint32
		peakWorkingSet, workingSet, qppp, qpp, qpnpp, qnpp, pf, peakPF uintptr
	}
	m.cb = uint32(unsafe.Sizeof(m))
	if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&m)), uintptr(m.cb)); r == 0 {
		return 0, 0, 0, false
	}
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &c, &e, &k, &u); err != nil {
		return 0, 0, 0, false
	}
	ticks := func(f windows.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return time.Duration((ticks(k) + ticks(u)) * 100), uint64(m.workingSet), uint64(m.peakWorkingSet), true
}
