//go:build windows

package clips

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The clip key (Alt+F8 unless the member picked another, keys.go) saves the
// last seconds from anywhere, the game in front included. RegisterHotKey on
// a thread of its own with a message loop.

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
	wmHotkey = 0x0312
	wmQuit   = 0x0012
	hotkeyID = 0x6C17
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

func registerHotkey(spec string, fn func()) (off func(), name string, err error) {
	mods, vk, hotkeyName, ok := ParseKey(spec)
	if !ok {
		return nil, "", fmt.Errorf("%q isn't a key the app can use", spec)
	}
	type started struct {
		tid uintptr
		err error
	}
	ch := make(chan started, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		tid, _, _ := procGetCurrentThreadId.Call()
		ok, _, e := procRegisterHotKey.Call(0, hotkeyID, uintptr(mods|modNoRepeat), uintptr(vk))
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
