//go:build windows

package clips

import (
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/glow-moe/glow-collector/internal/lang"
)

// The note on screen while playing (Sam 12-15): "Recording" when the buffer
// starts for a game, "Clip saved" on the clip key or a big play, "Screenshot
// saved". A small box top right of the main screen for a couple of seconds:
// it never takes the focus, clicks go through it, and Windows keeps it out
// of every capture (WDA_EXCLUDEFROMCAPTURE), so it isn't in the clip.
// Exclusive full-screen games draw over it; borderless and windowed ones
// (most games now) show it.

var (
	gdi32                        = windows.NewLazySystemDLL("gdi32.dll")
	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procSetWindowPos             = user32.NewProc("SetWindowPos")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetTimer                 = user32.NewProc("SetTimer")
	procKillTimer                = user32.NewProc("KillTimer")
	procBeginPaint               = user32.NewProc("BeginPaint")
	procEndPaint                 = user32.NewProc("EndPaint")
	procFillRect                 = user32.NewProc("FillRect")
	procDrawTextW                = user32.NewProc("DrawTextW")
	procInvalidateRect           = user32.NewProc("InvalidateRect")
	procSetWindowRgn             = user32.NewProc("SetWindowRgn")
	procSetLayeredWindowAttribs  = user32.NewProc("SetLayeredWindowAttributes")
	procSetWindowDisplayAffinity = user32.NewProc("SetWindowDisplayAffinity")
	procGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
	procSystemParametersInfoW    = user32.NewProc("SystemParametersInfoW")
	procCreateSolidBrush         = gdi32.NewProc("CreateSolidBrush")
	procCreateFontW              = gdi32.NewProc("CreateFontW")
	procSelectObject             = gdi32.NewProc("SelectObject")
	procDeleteObject             = gdi32.NewProc("DeleteObject")
	procSetTextColor             = gdi32.NewProc("SetTextColor")
	procSetBkMode                = gdi32.NewProc("SetBkMode")
	procCreateRoundRectRgn       = gdi32.NewProc("CreateRoundRectRgn")
)

const (
	wsPopup            = 0x80000000
	wsExTopmost        = 0x00000008
	wsExToolWindow     = 0x00000080
	wsExNoActivate     = 0x08000000
	wsExTransparent    = 0x00000020
	wsExLayered        = 0x00080000
	swHide             = 0
	swShowNoActivate   = 4
	swpNoActivate      = 0x0010
	swpShowWindow      = 0x0040
	wmPaint            = 0x000F
	wmTimer            = 0x0113
	wmToast            = 0x0400 + 0x47 // WM_USER + n: show the note set in toast
	lwaAlpha           = 0x2
	wdaExcludeCapture  = 0x11
	dtSingleLine       = 0x20
	dtEndEllipsis      = 0x8000
	dtNoPrefix         = 0x800
	transparentBk      = 1
	spiGetWorkArea     = 0x0030
	toastTimer         = 1
	toastShowFor       = 2600 * time.Millisecond
	hwndTopmost        = ^uintptr(0) // (HWND)-1
	colorBG            = 0x00240F1A  // #1A0F24 as 0x00BBGGRR
	colorPink          = 0x00B56FFF  // #FF6FB5
	colorText          = 0x00FFFFFF
	colorSoft          = 0x00D0ACB9 // #B9ACD0
	fwBold, fwSemibold = 700, 600
)

type wndClassEx struct {
	size, style                   uint32
	proc                          uintptr
	clsExtra, wndExtra            int32
	instance, icon, cursor, brush uintptr
	menuName, className           *uint16
	iconSm                        uintptr
}

type paintStruct struct {
	hdc       uintptr
	erase     int32
	rc        rect
	restore   int32
	incUpdate int32
	reserved  [32]byte
}

var toast struct {
	once        sync.Once
	mu          sync.Mutex
	hwnd        uintptr
	title, line string
}

// showToast puts the note up (replacing one still showing).
func showToast(title, line string) {
	toast.once.Do(startToast)
	toast.mu.Lock()
	toast.title, toast.line = lang.T(title), lang.T(line)
	h := toast.hwnd
	toast.mu.Unlock()
	if h != 0 {
		procPostMessageW.Call(h, wmToast, 0, 0)
	}
}

// startToast makes the window on a thread of its own with a message loop.
func startToast() {
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		cls, _ := windows.UTF16PtrFromString("GlowLiveClipNote")
		mod, _, _ := procGetModuleHandleW.Call(0)
		wc := wndClassEx{proc: windows.NewCallback(toastProc), instance: mod, className: cls}
		wc.size = uint32(unsafe.Sizeof(wc))
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		h, _, _ := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExTransparent|wsExLayered,
			uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(cls)), wsPopup, 0, 0, 10, 10, 0, 0, mod, 0)
		if h != 0 {
			procSetLayeredWindowAttribs.Call(h, 0, 238, lwaAlpha)
			procSetWindowDisplayAffinity.Call(h, wdaExcludeCapture)
		}
		toast.mu.Lock()
		toast.hwnd = h
		toast.mu.Unlock()
		close(ready)
		if h == 0 {
			return
		}
		var m winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if r == 0 || int32(r) == -1 {
				return
			}
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	<-ready
}

// px turns 96-DPI pixels into the window's own.
func px(h uintptr) func(int32) int32 {
	dpi, _, _ := procGetDpiForWindow.Call(h)
	if dpi == 0 {
		dpi = 96
	}
	return func(v int32) int32 { return v * int32(dpi) / 96 }
}

// toastSize is the box in pixels for the window's DPI.
func toastSize(h uintptr) (w, ht, gap int32) {
	s := px(h)
	return s(300), s(62), s(18)
}

func toastProc(h, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmToast:
		w, ht, gap := toastSize(h)
		var work rect
		procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&work)), 0)
		x, y := work.right-w-gap, work.top+gap
		rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(ht+1), uintptr(ht/3), uintptr(ht/3))
		procSetWindowRgn.Call(h, rgn, 1) // the window owns the region now
		procSetWindowPos.Call(h, hwndTopmost, uintptr(x), uintptr(y), uintptr(w), uintptr(ht), swpNoActivate|swpShowWindow)
		procShowWindow.Call(h, swShowNoActivate)
		procInvalidateRect.Call(h, 0, 1)
		procKillTimer.Call(h, toastTimer)
		procSetTimer.Call(h, toastTimer, uintptr(toastShowFor.Milliseconds()), 0)
		return 0
	case wmTimer:
		procKillTimer.Call(h, toastTimer)
		procShowWindow.Call(h, swHide)
		return 0
	case wmPaint:
		paintToast(h)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(h, msg, wp, lp)
	return r
}

func paintToast(h uintptr) {
	var ps paintStruct
	dc, _, _ := procBeginPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
	defer procEndPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
	w, ht, _ := toastSize(h)
	s := px(h)
	fill := func(r rect, color uintptr) {
		b, _, _ := procCreateSolidBrush.Call(color)
		procFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), b)
		procDeleteObject.Call(b)
	}
	fill(rect{0, 0, w, ht}, colorBG)
	fill(rect{0, 0, s(5), ht}, colorPink) // the pink edge
	toast.mu.Lock()
	title, line := toast.title, toast.line
	toast.mu.Unlock()
	face, _ := windows.UTF16PtrFromString("Segoe UI")
	text := func(s string, size, weight int32, color uintptr, r rect) {
		f, _, _ := procCreateFontW.Call(uintptr(-size), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
		old, _, _ := procSelectObject.Call(dc, f)
		procSetTextColor.Call(dc, color)
		procSetBkMode.Call(dc, transparentBk)
		u, _ := windows.UTF16FromString(s)
		procDrawTextW.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&r)), dtSingleLine|dtEndEllipsis|dtNoPrefix)
		procSelectObject.Call(dc, old)
		procDeleteObject.Call(f)
	}
	left := s(20)
	text(title, s(17), fwBold, colorText, rect{left, s(10), w - s(14), s(32)})
	if line != "" {
		text(line, s(13), fwSemibold, colorSoft, rect{left, s(33), w - s(14), s(54)})
	}
}
