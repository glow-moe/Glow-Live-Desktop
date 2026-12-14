//go:build windows

package clips

import (
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// CopyFile puts a file on the clipboard the way Explorer's Copy does
// (CF_HDROP), so Ctrl+V in Discord or a chat attaches the clip itself.

var (
	procOpenClipboard    = user32.NewProc("OpenClipboard")
	procCloseClipboard   = user32.NewProc("CloseClipboard")
	procEmptyClipboard   = user32.NewProc("EmptyClipboard")
	procSetClipboardData = user32.NewProc("SetClipboardData")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procGlobalFree       = kernel32.NewProc("GlobalFree")
	procRtlMoveMemory    = kernel32.NewProc("RtlMoveMemory")
)

const (
	cfHDrop      = 15
	gmemMoveable = 0x0002
	gmemZeroInit = 0x0040
)

// dropFiles is DROPFILES: where the names start, and that they're wide.
type dropFiles struct {
	pFiles uint32
	ptX    int32
	ptY    int32
	fNC    int32
	fWide  int32
}

func CopyFile(path string) error {
	name, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	name = append(name, 0) // the list ends with an empty name
	head := uint32(unsafe.Sizeof(dropFiles{}))
	size := uintptr(head) + uintptr(len(name))*2
	// The block as it goes on the clipboard: DROPFILES, then the name.
	data := make([]byte, size)
	df := dropFiles{pFiles: head, fWide: 1}
	copy(data, unsafe.Slice((*byte)(unsafe.Pointer(&df)), head))
	copy(data[head:], unsafe.Slice((*byte)(unsafe.Pointer(&name[0])), len(name)*2))
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := procOpenClipboard.Call(0); ok == 0 {
		return errors.New("the clipboard is busy, try again")
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	h, _, _ := procGlobalAlloc.Call(gmemMoveable|gmemZeroInit, size)
	if h == 0 {
		return errors.New("no memory for the clipboard")
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return errors.New("no memory for the clipboard")
	}
	procRtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&data[0])), size)
	procGlobalUnlock.Call(h)
	if r, _, _ := procSetClipboardData.Call(cfHDrop, h); r == 0 {
		procGlobalFree.Call(h)
		return errors.New("the clipboard didn't take it")
	}
	return nil // the clipboard owns the memory now
}
