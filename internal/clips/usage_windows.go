//go:build windows

package clips

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// What recording costs: CPU time and memory of ffmpeg and this app, read
// from Windows (the window shows it, so "it doesn't slow the game" is a
// number anyone can see).

var procK32GetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

// procCost is a process's CPU time so far (100 ns units) and its memory in
// use (working set, bytes). ok is false when it can't be read.
func procCost(pid int) (cpu uint64, mem uint64, ok bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, 0, false
	}
	defer windows.CloseHandle(h)
	var c, e, k, u windows.Filetime
	if windows.GetProcessTimes(h, &c, &e, &k, &u) != nil {
		return 0, 0, false
	}
	cpu = uint64(k.HighDateTime)<<32 | uint64(k.LowDateTime) + uint64(u.HighDateTime)<<32 | uint64(u.LowDateTime)
	pm := processMemoryCounters{cb: uint32(unsafe.Sizeof(processMemoryCounters{}))}
	if r, _, _ := procK32GetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pm)), uintptr(pm.cb)); r != 0 {
		mem = uint64(pm.workingSetSize)
	}
	return cpu, mem, true
}

func selfPID() int { return os.Getpid() }

func (r *winRecorder) pid() int {
	if r.cmd == nil || r.cmd.Process == nil {
		return 0
	}
	return r.cmd.Process.Pid
}

// procMem is a process's working set and private memory (bytes).
func procMem(pid int) (ws, priv uint64, ok bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, 0, false
	}
	defer windows.CloseHandle(h)
	pm := processMemoryCounters{cb: uint32(unsafe.Sizeof(processMemoryCounters{}))}
	if r, _, _ := procK32GetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pm)), uintptr(pm.cb)); r == 0 {
		return 0, 0, false
	}
	return uint64(pm.workingSetSize), uint64(pm.pagefileUsage), true
}

var procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")

// freeRAM is the PC's free physical memory (bytes), 0 when unknown.
func freeRAM() uint64 {
	var st struct {
		length, memoryLoad                          uint32
		totalPhys, availPhys, totalPage, availPage  uint64
		totalVirtual, availVirtual, availExtVirtual uint64
	}
	st.length = uint32(unsafe.Sizeof(st))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&st))); r == 0 {
		return 0
	}
	return st.availPhys
}
