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

// moveBottomRight parks the widget in the bottom-right corner (above the
// taskbar), always-on-top, and snaps it back there if the user drags it away -
// the same pinned-widget behavior as the Linux build. The heavy lifting lives
// in the tray_windows.go cgo block so the window subclass stays a single unit.
func moveBottomRight(win unsafe.Pointer, w, h int) {
	pinBottomRight(win, w, h)
}
