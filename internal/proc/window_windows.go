//go:build windows

package proc

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procIsWindow      = user32.NewProc("IsWindow")
	procIsIconic      = user32.NewProc("IsIconic")
	procGetClientRect = user32.NewProc("GetClientRect")
	procFindWindowExW = user32.NewProc("FindWindowExW")

	procDwmGetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")
)

// Under this a window is a splash or a dialog, not the game.
const minGameW, minGameH = 320, 200

// WindowNow is how a window is right now; not ok once it's gone.
func WindowNow(hwnd uintptr) (Window, bool) {
	if v, _, _ := procIsWindow.Call(hwnd); v == 0 {
		return Window{}, false
	}
	w := Window{HWND: hwnd, PID: windowPID(hwnd)}
	v, _, _ := procIsIconic.Call(hwnd)
	w.Min = v != 0
	var r rect
	if v, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); v != 0 {
		scale := realScale(hwnd)
		w.W, w.H = int(float64(r.right)*scale), int(float64(r.bottom)*scale)
	}
	return w, true
}

// realScale is how many real pixels Windows shows this app as one, on a
// screen set to 125% or more: it tells sizes smaller than they are to an app
// that doesn't ask otherwise. The window manager always tells the real ones.
func realScale(hwnd uintptr) float64 {
	var told, real rect
	if v, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&told))); v == 0 || told.right <= told.left {
		return 1
	}
	const extendedFrameBounds = 9
	if hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, extendedFrameBounds, uintptr(unsafe.Pointer(&real)), unsafe.Sizeof(real)); hr != 0 {
		return 1
	}
	// The two differ by a thin border as well: to the nearest quarter.
	s := math.Round(float64(real.right-real.left)/float64(told.right-told.left)*4) / 4
	return max(s, 1)
}

// windowPID is the process a window belongs to. A Store app's window belongs
// to Windows' frame; the app itself is a window inside it.
func windowPID(hwnd uintptr) uint32 {
	var pid uint32
	_, _, _ = procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if className(hwnd) == "ApplicationFrameWindow" {
		cls, _ := windows.UTF16PtrFromString("Windows.UI.Core.CoreWindow")
		if in, _, _ := procFindWindowExW.Call(hwnd, 0, uintptr(unsafe.Pointer(cls)), 0); in != 0 {
			_, _, _ = procGetWindowThreadProcessID.Call(in, uintptr(unsafe.Pointer(&pid)))
		}
	}
	return pid
}

func className(hwnd uintptr) string {
	var cls [64]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&cls[0])), uintptr(len(cls)))
	return windows.UTF16ToString(cls[:n])
}

func windowTitle(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

// Windows keeps every callback made for the life of the program, so there's
// one, and one list at a time.
var (
	topMu   sync.Mutex
	topList []uintptr
	topCB   = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(hwnd, _ uintptr) uintptr {
			topList = append(topList, hwnd)
			return 1
		})
	})
)

// topWindows are the visible windows, front to back.
func topWindows() []uintptr {
	topMu.Lock()
	defer topMu.Unlock()
	topList = nil
	_, _, _ = procEnumWindows.Call(topCB(), 0)
	out := topList[:0:0]
	for _, h := range topList {
		if v, _, _ := procIsWindowVisible.Call(h); v != 0 {
			out = append(out, h)
		}
	}
	return out
}

// GameWindow is the game's window: the biggest one its process shows. A
// minimized one counts (Min) when it's all there is.
func GameWindow(t Target) (Window, bool) {
	exes := map[uint32]string{}
	if t.PID == 0 {
		snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
		if err != nil {
			return Window{}, false
		}
		var e windows.ProcessEntry32
		e.Size = uint32(unsafe.Sizeof(e))
		for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
			exes[e.ProcessID] = windows.UTF16ToString(e.ExeFile[:])
		}
		_ = windows.CloseHandle(snap)
	}
	named := gameExes[t.Key] != nil || t.Key == "splitcraft" || t.Key == "pc" || t.Key == "forza"
	steam := map[uint32]bool{}
	var best Window
	for _, h := range topWindows() {
		w, ok := WindowNow(h)
		if !ok || w.PID == 0 || int(w.PID) == os.Getpid() || shellClasses[className(h)] {
			continue
		}
		if !w.Min && (w.W < minGameW || w.H < minGameH) {
			continue
		}
		switch {
		case t.PID != 0:
			ok = w.PID == t.PID
		case named:
			exe := exes[w.PID]
			ok = exe != "" && t.exeFits(exe) && (!isJava(exe) || MinecraftTitle(windowTitle(h)))
		case t.AppID != 0:
			fits, seen := steam[w.PID]
			if !seen {
				fits = steamPathIs(exePath(w.PID), func(lib string) ([]byte, error) {
					return os.ReadFile(filepath.Join(lib, fmt.Sprintf("appmanifest_%d.acf", t.AppID)))
				})
				steam[w.PID] = fits
			}
			ok = fits
		default:
			ok = false
		}
		if !ok {
			continue
		}
		if best.HWND == 0 || (best.Min && !w.Min) || (best.Min == w.Min && w.W*w.H > best.W*best.H) {
			best = w
		}
	}
	return best, best.HWND != 0
}

// exePath is where a program runs from, with the least Windows lets anyone
// ask (what Task Manager asks). "" when it won't say.
func exePath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}
