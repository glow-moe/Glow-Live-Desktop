//go:build windows

package clips

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The clip key: Alt+F8 saves the last seconds from anywhere, the game in
// front included. RegisterHotKey on a thread of its own with a message loop.

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterHotKey     = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey   = user32.NewProc("UnregisterHotKey")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procPostThreadMessageW = user32.NewProc("PostThreadMessageW")
	procGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")
)

const (
	modAlt      = 0x0001
	modNoRepeat = 0x4000
	vkF8        = 0x77
	wmHotkey    = 0x0312
	wmQuit      = 0x0012
	hotkeyID    = 0x6C17
	hotkeyName  = "Alt+F8"
)

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      [2]int32
	private uint32
}

func registerHotkey(fn func()) (off func(), name string, err error) {
	type started struct {
		tid uintptr
		err error
	}
	ch := make(chan started, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		tid, _, _ := procGetCurrentThreadId.Call()
		ok, _, e := procRegisterHotKey.Call(0, hotkeyID, modAlt|modNoRepeat, vkF8)
		if ok == 0 {
			ch <- started{err: fmt.Errorf("%s is taken by another app (%v)", hotkeyName, e)}
			return
		}
		defer procUnregisterHotKey.Call(0, hotkeyID)
		ch <- started{tid: tid}
		var m winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if r == 0 || int32(r) == -1 {
				return
			}
			if m.message == wmHotkey && m.wParam == hotkeyID {
				go fn()
			}
		}
	}()
	s := <-ch
	if s.err != nil {
		return nil, "", s.err
	}
	return func() { procPostThreadMessageW.Call(s.tid, wmQuit, 0, 0) }, hotkeyName, nil
}
