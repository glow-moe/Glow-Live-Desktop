//go:build windows

package clips

import (
	"os"
	"unsafe"
)

var (
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowRect            = user32.NewProc("GetWindowRect")
	procMonitorFromWindow        = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW          = user32.NewProc("GetMonitorInfoW")
	procGetClientRect            = user32.NewProc("GetClientRect")
	procClientToScreen           = user32.NewProc("ClientToScreen")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
)

type rect struct{ left, top, right, bottom int32 }

type monitorInfo struct {
	size    uint32
	monitor rect
	work    rect
	flags   uint32
}

const (
	monitorDefaultToNearest = 2
	monitorInfoPrimary      = 1
)

// sampleFocus is what's in front right now: its process, and whether it
// fills the primary screen (the one the buffer records).
func sampleFocus() (pid uint32, full bool) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return 0, false
	}
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	var r rect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return pid, false
	}
	mon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
	mi := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return pid, false
	}
	m := mi.monitor
	full = mi.flags&monitorInfoPrimary != 0 && r.left <= m.left && r.top <= m.top && r.right >= m.right && r.bottom >= m.bottom
	return pid, full
}

// The desktop and the taskbar: never a game.
var shellClasses = map[string]bool{"Progman": true, "WorkerW": true, "Shell_TrayWnd": true, "Shell_SecondaryTrayWnd": true}

// shotArea is the front window's own picture (its inside, no title bar or
// border) as a share of the main screen, the one the buffer records. Not ok
// when nothing is in front, it's the desktop or the taskbar or this app, or
// less than half of it is on the main screen.
func shotArea() (area, bool) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return area{}, false
	}
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 || int(pid) == os.Getpid() {
		return area{}, false
	}
	var cls [64]uint16
	if n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&cls[0])), uintptr(len(cls))); n > 0 && shellClasses[windowsUTF16(cls[:n])] {
		return area{}, false
	}
	var c rect
	if ok, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&c))); ok == 0 {
		return area{}, false
	}
	tl := [2]int32{0, 0}
	if ok, _, _ := procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&tl))); ok == 0 {
		return area{}, false
	}
	win := rect{left: tl[0], top: tl[1], right: tl[0] + c.right, bottom: tl[1] + c.bottom}
	mon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
	mi := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 || mi.flags&monitorInfoPrimary == 0 {
		return area{}, false
	}
	m := mi.monitor
	return areaOf([4]int32{win.left, win.top, win.right, win.bottom}, [4]int32{m.left, m.top, m.right, m.bottom})
}

func windowsUTF16(u []uint16) string {
	r := make([]rune, len(u))
	for i, c := range u {
		r[i] = rune(c)
	}
	return string(r)
}
