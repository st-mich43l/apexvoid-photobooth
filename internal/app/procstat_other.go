//go:build !windows

package app

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// processHandles is the number of OS handles held by this process (Windows only).
func processHandles() int { return 0 }

// processUsage is the CPU time spent by this process and its resident memory,
// now and at its highest. ok is false where the platform does not say.
func processUsage() (cpu time.Duration, workingSet, peak uint64, ok bool) {
	var r syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &r); err != nil {
		return 0, 0, 0, false
	}
	cpu = time.Duration(r.Utime.Nano() + r.Stime.Nano())
	peak = uint64(r.Maxrss)
	if runtime.GOOS != "darwin" { // kilobytes everywhere but macOS
		peak <<= 10
	}
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 1 {
			pages, _ := strconv.ParseUint(f[1], 10, 64)
			workingSet = pages * uint64(os.Getpagesize())
		}
	}
	return cpu, workingSet, peak, true
}
