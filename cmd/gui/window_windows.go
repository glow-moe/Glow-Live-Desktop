//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procDwmSetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")

// darkTitle makes the title bar dark (or light again) with the window's theme
// (DWMWA_USE_IMMERSIVE_DARK_MODE, Windows 10 20H1 and later; ignored before).
func darkTitle(win unsafe.Pointer, on bool) {
	if win == nil || procDwmSetWindowAttribute.Find() != nil {
		return
	}
	var v int32
	if on {
		v = 1
	}
	_, _, _ = procDwmSetWindowAttribute.Call(uintptr(win), 20, uintptr(unsafe.Pointer(&v)), 4)
}

// moveBottomRight shows the small widget: in the bottom-right corner (above
// the taskbar), or where the person dragged it, always on top and whole on the
// screen. It goes by the window's real size, so w and h aren't needed here
// (the Linux build uses them).
func moveBottomRight(win unsafe.Pointer, _, _ int) {
	pinWidget(win)
}

var (
	user32w               = windows.NewLazySystemDLL("user32.dll")
	procGetWindowLongPtrW = user32w.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW = user32w.NewProc("SetWindowLongPtrW")
	procMonitorFromWindow = user32w.NewProc("MonitorFromWindow")
	procGetMonitorInfoW   = user32w.NewProc("GetMonitorInfoW")
	procSetWindowPosW     = user32w.NewProc("SetWindowPos")
	procGetWindowRectW    = user32w.NewProc("GetWindowRect")
	fullSaved             struct {
		on    bool
		style uintptr
		rect  winRect
	}
)

const (
	gwlStyle           = ^uintptr(15) // GWL_STYLE (-16)
	wsOverlappedWindow = 0x00CF0000
	monitorNearest     = 2
	swpNoZOrder        = 0x0004
	swpNoOwnerZOrder   = 0x0200
	swpFrameChanged    = 0x0020
	swpShowWindow      = 0x0040
)

type winRect struct{ Left, Top, Right, Bottom int32 }

// fullWindow: a clip played full screen fills the whole monitor the window
// is on, no frame or taskbar (the page's own full screen only fills the
// window); off puts the frame, size and place back.
func fullWindow(win unsafe.Pointer, on bool) {
	if win == nil || on == fullSaved.on {
		return
	}
	h := uintptr(win)
	if on {
		style, _, _ := procGetWindowLongPtrW.Call(h, gwlStyle)
		var r winRect
		if ok, _, _ := procGetWindowRectW.Call(h, uintptr(unsafe.Pointer(&r))); ok == 0 {
			return
		}
		mon, _, _ := procMonitorFromWindow.Call(h, monitorNearest)
		mi := struct {
			size          uint32
			monitor, work winRect
			flags         uint32
		}{}
		mi.size = uint32(unsafe.Sizeof(mi))
		if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
			return
		}
		fullSaved.on, fullSaved.style, fullSaved.rect = true, style, r
		_, _, _ = procSetWindowLongPtrW.Call(h, gwlStyle, style&^wsOverlappedWindow)
		m := mi.monitor
		_, _, _ = procSetWindowPosW.Call(h, 0, uintptr(m.Left), uintptr(m.Top), uintptr(m.Right-m.Left), uintptr(m.Bottom-m.Top),
			swpNoOwnerZOrder|swpFrameChanged|swpShowWindow)
		return
	}
	fullSaved.on = false
	_, _, _ = procSetWindowLongPtrW.Call(h, gwlStyle, fullSaved.style)
	r := fullSaved.rect
	_, _, _ = procSetWindowPosW.Call(h, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top),
		swpNoZOrder|swpNoOwnerZOrder|swpFrameChanged|swpShowWindow)
}
