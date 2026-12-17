//go:build windows

// Package proc answers "is this game's client open?" from the process list
// (Roblox, Fortnite), without opening or touching the process.
package proc

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Names lists the running processes' exe names, lowercase ("starrail.exe").
func Names() map[string]bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	out := map[string]bool{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		out[strings.ToLower(windows.UTF16ToString(e.ExeFile[:]))] = true
	}
	return out
}

// Running reports whether a process with one of these exe names is running.
func Running(exes ...string) bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		name := windows.UTF16ToString(e.ExeFile[:])
		for _, x := range exes {
			if strings.EqualFold(name, x) {
				return true
			}
		}
	}
	return false
}

var (
	user32                       = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
)

// WindowTitles lists the titles of the visible windows whose process runs one
// of these exes ("javaw.exe"), for a game that only its window names.
func WindowTitles(exes ...string) []string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	pids := map[uint32]bool{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		name := windows.UTF16ToString(e.ExeFile[:])
		for _, x := range exes {
			if strings.EqualFold(name, x) {
				pids[e.ProcessID] = true
			}
		}
	}
	windows.CloseHandle(snap)
	if len(pids) == 0 {
		return nil
	}
	var out []string
	cb := windows.NewCallback(func(hwnd, _ uintptr) uintptr {
		if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
			return 1
		}
		var pid uint32
		_, _, _ = procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if !pids[pid] {
			return 1
		}
		buf := make([]uint16, 256)
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 0 {
			out = append(out, windows.UTF16ToString(buf[:n]))
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	return out
}

var (
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procGetWindowRect       = user32.NewProc("GetWindowRect")
	procMonitorFromWindow   = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
	procGetClassNameW       = user32.NewProc("GetClassNameW")
)

type rect struct{ left, top, right, bottom int32 }

type monitorInfo struct {
	size    uint32
	monitor rect
	work    rect
	flags   uint32
}

// The desktop and the taskbar fill the screen too: never a game.
var shellClasses = map[string]bool{"Progman": true, "WorkerW": true, "Shell_TrayWnd": true, "Shell_SecondaryTrayWnd": true}

// FullscreenFront is the window in front when it covers the whole main screen
// (a game in full screen or borderless): its process and exe name.
func FullscreenFront() (pid uint32, exe string, ok bool) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return 0, "", false
	}
	_, _, _ = procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 || int(pid) == windows.Getpid() {
		return 0, "", false
	}
	var cls [64]uint16
	if n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&cls[0])), uintptr(len(cls))); n > 0 && shellClasses[windows.UTF16ToString(cls[:n])] {
		return 0, "", false
	}
	var r rect
	if v, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); v == 0 {
		return 0, "", false
	}
	mon, _, _ := procMonitorFromWindow.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
	mi := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if v, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); v == 0 {
		return 0, "", false
	}
	m := mi.monitor
	if mi.flags&1 == 0 || r.left > m.left || r.top > m.top || r.right < m.right || r.bottom < m.bottom {
		return 0, "", false // not the main screen (the one clips record), or not all of it
	}
	exe = ExeOf(pid)
	return pid, exe, exe != ""
}

// ExeOf is a running process's exe name as Windows has it ("" once it's gone).
func ExeOf(pid uint32) string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == pid {
			return windows.UTF16ToString(e.ExeFile[:])
		}
	}
	return ""
}
