//go:build windows

package clips

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The clip key (F8 unless the member picked another, keys.go) saves the last
// seconds from anywhere, the game in front included.
//   - One key alone (F8, F5, `): a low-level keyboard hook that only listens.
//     The key still reaches the game and every other app (F5 still refreshes,
//     the game's own F-key still works); a held key counts once.
//   - With Ctrl/Alt/Shift/Win: RegisterHotKey, as before.
// Each on a thread of its own with a message loop.

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterHotKey     = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey   = user32.NewProc("UnregisterHotKey")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procPostThreadMessageW = user32.NewProc("PostThreadMessageW")
	procGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")

	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
)

const (
	whKeyboardLL = 13
	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105
)

// kbdLLHook is KBDLLHOOKSTRUCT.
type kbdLLHook struct {
	vk, scan, flags, time uint32
	extra                 uintptr
}

// The keys the hooks listen for (the clip key, the screenshot key), each
// with its own hook thread; a held key counts once.
type hookKey struct {
	fn   func()
	down bool
}

var hook struct {
	mu   sync.Mutex
	keys map[uint32]*hookKey
}

// hookProc sees every key on its way and always passes it on.
var hookProc = windows.NewCallback(func(code int, wparam, lparam uintptr) uintptr {
	if code >= 0 && lparam != 0 {
		var k kbdLLHook
		procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&k)), lparam, unsafe.Sizeof(k))
		hook.mu.Lock()
		if hk := hook.keys[k.vk]; hk != nil && hk.fn != nil {
			switch wparam {
			case wmKeyDown, wmSysKeyDown:
				if !hk.down {
					hk.down = true
					go hk.fn()
				}
			case wmKeyUp, wmSysKeyUp:
				hk.down = false
			}
		}
		hook.mu.Unlock()
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(code), wparam, lparam)
	return r
})

// listenKey puts the hook in for one key, alone.
func listenKey(vk uint32, name string, fn func()) (func(), string, error) {
	type started struct {
		tid uintptr
		err error
	}
	ch := make(chan started, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		tid, _, _ := procGetCurrentThreadId.Call()
		hook.mu.Lock()
		if hook.keys == nil {
			hook.keys = map[uint32]*hookKey{}
		}
		if hook.keys[vk] != nil {
			hook.mu.Unlock()
			ch <- started{err: fmt.Errorf("%s is already the other key", name)}
			return
		}
		mine := &hookKey{fn: fn}
		hook.keys[vk] = mine
		hook.mu.Unlock()
		drop := func() {
			hook.mu.Lock()
			if hook.keys[vk] == mine {
				delete(hook.keys, vk)
			}
			hook.mu.Unlock()
		}
		mod, _, _ := procGetModuleHandleW.Call(0)
		h, _, e := procSetWindowsHookExW.Call(whKeyboardLL, hookProc, mod, 0)
		if h == 0 {
			drop()
			ch <- started{err: fmt.Errorf("%s couldn't be listened for (%v)", name, e)}
			return
		}
		defer func() {
			procUnhookWindowsHookEx.Call(h)
			drop()
		}()
		ch <- started{tid: tid}
		var m winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if r == 0 || int32(r) == -1 {
				return
			}
		}
	}()
	s := <-ch
	if s.err != nil {
		return nil, "", s.err
	}
	return func() { procPostThreadMessageW.Call(s.tid, wmQuit, 0, 0) }, name, nil
}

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
	if mods == 0 {
		return listenKey(vk, hotkeyName, fn)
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
