//go:build windows

package clips

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32                  = windows.NewLazySystemDLL("shell32.dll")
	procSHBrowseForFolderW   = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW = shell32.NewProc("SHGetPathFromIDListW")
)

type browseInfo struct {
	owner       uintptr
	root        uintptr
	displayName *uint16
	title       *uint16
	flags       uint32
	fn          uintptr
	lParam      uintptr
	image       int32
}

const (
	bifReturnOnlyFSDirs = 0x0001
	bifNewDialogStyle   = 0x0040
)

// PickFolder asks Windows for a folder (the clips folder). ok is false when
// the member closed the dialog.
func PickFolder(title string) (string, bool) {
	type result struct {
		path string
		ok   bool
	}
	done := make(chan result, 1)
	go func() {
		// The dialog needs a COM apartment on its own thread.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		_, _, _ = procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
		defer procCoUninitialize.Call()
		name := make([]uint16, 260)
		t, _ := syscall.UTF16PtrFromString(title)
		owner, _, _ := procGetForegroundWindow.Call()
		bi := browseInfo{owner: owner, displayName: &name[0], title: t, flags: bifReturnOnlyFSDirs | bifNewDialogStyle}
		pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
		if pidl == 0 {
			done <- result{}
			return
		}
		defer procCoTaskMemFree.Call(pidl)
		buf := make([]uint16, 1024)
		if ok, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&buf[0]))); ok == 0 {
			done <- result{}
			return
		}
		done <- result{syscall.UTF16ToString(buf), true}
	}()
	r := <-done
	return r.path, r.ok && r.path != ""
}
