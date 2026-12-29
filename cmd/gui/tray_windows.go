//go:build windows

package main

/*
#cgo LDFLAGS: -lshell32 -luser32 -lgdi32
#include <windows.h>
#include <shellapi.h>
#include <string.h>

#define GLOW_TRAY_MSG (WM_APP + 1)
#define GLOW_ID_OPEN    0xF001
#define GLOW_ID_QUIT    0xF002
#define GLOW_ID_PROFILE 0xF003
#define GLOW_ID_STATUS  0xF004
#define GLOW_ID_HIDE_HOUR 0xF005
#define GLOW_ID_HIDE_GAME 0xF006
#define GLOW_ID_SHOW_DC   0xF007
#define GLOW_ID_HIDE_PROF 0xF008
#define GLOW_ID_SHOW_PROF 0xF009

extern void glowTrayProfile();
extern void glowTrayBalloon();
extern void glowTrayHideHour();
extern void glowTrayHideGame();
extern void glowTrayShowDiscord();
extern void glowTrayQuitting();
extern void glowTrayHideProfile();
extern void glowTrayShowProfile();
extern void glowEndSession();

// Tray status line (menu + tooltip) and whether the alert icon is showing.
static wchar_t g_status[128] = L"glow L!VE";
static int g_alert = 0;
static int g_hasProfile = 0;
// Discord hide state for the menu: hidden now, and a game running (the
// "until I leave this game" item needs one).
static int g_dcHidden = 0;
static int g_inGame = 0;
// Kept off the glow.moe profile for now (its own hide, apart from Discord).
static int g_profHidden = 0;
static HWND g_trayHwnd = NULL;
// The menu's words, in the order of trayMenu below (glow_menu_text sets them).
static wchar_t g_menu[8][96];
static void glow_menu_text(int i, const wchar_t *s) { lstrcpynW(g_menu[i], s, 96); }

// Original webview window procedure, so unhandled messages still reach it.
static WNDPROC g_orig = NULL;
// Show the "still here" balloon only the first time we hide to tray.
static int g_balloonShown = 0;
// The app icon, loaded once from the embedded resource (id 1 in icon.rc).
static HICON g_icon = NULL;
// The small widget's place. It opens in the bottom-right corner; once the
// person drags it (g_moved) it stays where they put it. g_pinned: the widget
// is showing, not the big Clips / Settings window. g_drag: being dragged now.
static int g_wantX = 0, g_wantY = 0, g_moved = 0, g_pinned = 0, g_drag = 0;

// glow_spot works out where a w x h window goes inside a work area: the
// corner (clear of the tray's flyouts), or the wanted spot when there is one,
// always whole on the screen. A window bigger than the area keeps its title
// bar and left edge in view.
static void glow_spot(int l, int t, int r, int b, int w, int h, int moved, int wantX, int wantY, int *x, int *y) {
    *x = moved ? wantX : r - w - 16;
    *y = moved ? wantY : b - h - 52;
    if (*x + w > r) *x = r - w;
    if (*y + h > b) *y = b - h;
    if (*x < l) *x = l;
    if (*y < t) *y = t;
}

// glow_place puts the widget in its spot. It goes by the window's real size:
// Windows' display scaling makes it bigger than the size asked for, and
// counting from that size left it cut off by the screen's edge.
static void glow_place(HWND hwnd, UINT flags) {
    RECT r, work;
    if (!GetWindowRect(hwnd, &r)) return;
    int w = r.right - r.left, h = r.bottom - r.top, x, y;
    if (!SystemParametersInfoW(SPI_GETWORKAREA, 0, &work, 0)) return;
    if (g_moved) {
        // The screen it was put on, or the nearest one if that's gone.
        RECT want = {g_wantX, g_wantY, g_wantX + w, g_wantY + h};
        MONITORINFO mi;
        mi.cbSize = sizeof(mi);
        if (GetMonitorInfoW(MonitorFromRect(&want, MONITOR_DEFAULTTONEAREST), &mi)) work = mi.rcWork;
    }
    glow_spot(work.left, work.top, work.right, work.bottom, w, h, g_moved, g_wantX, g_wantY, &x, &y);
    SetWindowPos(hwnd, HWND_TOPMOST, x, y, 0, 0, SWP_NOSIZE | SWP_NOACTIVATE | flags);
}

// glow_app_icon loads (once) the .exe's embedded icon so the titlebar, taskbar
// and tray all show the glow mark instead of the generic Windows icon.
static HICON g_alertIcon = NULL;

static HICON glow_app_icon(void) {
    if (!g_icon) {
        HINSTANCE hInst = GetModuleHandleW(NULL);
        g_icon = (HICON)LoadImageW(hInst, MAKEINTRESOURCEW(1), IMAGE_ICON,
            0, 0, LR_DEFAULTSIZE | LR_SHARED);
    }
    return g_icon;
}

// glow_alert_icon draws a red dot over the app icon (bottom-right quarter) so
// the tray shows at a glance that glow.moe is not receiving anything.
static HICON glow_alert_icon(void) {
    if (g_alertIcon) return g_alertIcon;
    HICON base = glow_app_icon();
    if (!base) return NULL;
    int sz = GetSystemMetrics(SM_CXSMICON);
    if (sz < 16) sz = 16;
    HDC screen = GetDC(NULL);
    HDC dc = CreateCompatibleDC(screen);
    BITMAPINFO bi;
    memset(&bi, 0, sizeof(bi));
    bi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
    bi.bmiHeader.biWidth = sz;
    bi.bmiHeader.biHeight = -sz;
    bi.bmiHeader.biPlanes = 1;
    bi.bmiHeader.biBitCount = 32;
    void *bits = NULL;
    HBITMAP color = CreateDIBSection(dc, &bi, DIB_RGB_COLORS, &bits, NULL, 0);
    HBITMAP old = (HBITMAP)SelectObject(dc, color);
    DrawIconEx(dc, 0, 0, base, sz, sz, 0, NULL, DI_NORMAL);
    // Red dot with a thin white rim, drawn straight into the 32-bit surface so
    // the alpha channel stays intact (GDI pens would zero it).
    unsigned int *px = (unsigned int *)bits;
    double cx = sz * 0.74, cy = sz * 0.74, r = sz * 0.24;
    for (int y = 0; y < sz; y++) {
        for (int x = 0; x < sz; x++) {
            double dx = x + 0.5 - cx, dy = y + 0.5 - cy;
            double d = dx * dx + dy * dy;
            if (d <= r * r) px[y * sz + x] = 0xFFFF3B5C;            // red
            else if (d <= (r + 1.2) * (r + 1.2)) px[y * sz + x] = 0xFFFFFFFF; // rim
        }
    }
    SelectObject(dc, old);
    HBITMAP mask = CreateBitmap(sz, sz, 1, 1, NULL);
    ICONINFO ii;
    memset(&ii, 0, sizeof(ii));
    ii.fIcon = TRUE;
    ii.hbmColor = color;
    ii.hbmMask = mask;
    g_alertIcon = CreateIconIndirect(&ii);
    DeleteObject(mask);
    DeleteObject(color);
    DeleteDC(dc);
    ReleaseDC(NULL, screen);
    return g_alertIcon;
}

static HICON glow_tray_icon(void) {
    HICON ic = g_alert ? glow_alert_icon() : NULL;
    if (!ic) ic = glow_app_icon();
    return ic;
}

static void glow_fill(NOTIFYICONDATAW *nid, HWND hwnd) {
    memset(nid, 0, sizeof(*nid));
    nid->cbSize = sizeof(*nid);
    nid->hWnd = hwnd;
    nid->uID = 1;
}

// Add the tray icon; if balloon is non-zero, also pop a "still running" notice.
static void glow_add_tray(HWND hwnd, int balloon) {
    NOTIFYICONDATAW nid;
    glow_fill(&nid, hwnd);
    nid.uFlags = NIF_ICON | NIF_MESSAGE | NIF_TIP;
    nid.uCallbackMessage = GLOW_TRAY_MSG;
    nid.hIcon = glow_tray_icon();
    if (!nid.hIcon) nid.hIcon = LoadIconW(NULL, (LPCWSTR)IDI_APPLICATION);
    lstrcpynW(nid.szTip, g_status, 128);
    g_trayHwnd = hwnd;
    Shell_NotifyIconW(NIM_ADD, &nid);
    if (balloon) {
        nid.uFlags = NIF_INFO;
        nid.dwInfoFlags = NIIF_INFO;
        lstrcpynW(nid.szInfoTitle, L"glow L!VE", 64);
        lstrcpynW(nid.szInfo,
            L"Still running here. Right-click the tray icon to quit.", 256);
        Shell_NotifyIconW(NIM_MODIFY, &nid);
    }
}

// glow_notify pops a quiet notice from the tray icon ("Clip saved"). Windows
// holds it while a game is full screen and shows it in the notification
// center instead.
static void glow_notify(const wchar_t *title, const wchar_t *text) {
    if (!g_trayHwnd) return;
    NOTIFYICONDATAW nid;
    glow_fill(&nid, g_trayHwnd);
    nid.uFlags = NIF_INFO;
    nid.dwInfoFlags = NIIF_INFO | NIIF_NOSOUND;
    lstrcpynW(nid.szInfoTitle, title, 64);
    lstrcpynW(nid.szInfo, text, 256);
    Shell_NotifyIconW(NIM_MODIFY, &nid);
}

static void glow_del_tray(HWND hwnd) {
    NOTIFYICONDATAW nid;
    glow_fill(&nid, hwnd);
    Shell_NotifyIconW(NIM_DELETE, &nid);
}

static void glow_restore(HWND hwnd) {
    ShowWindow(hwnd, SW_SHOW);
    ShowWindow(hwnd, SW_RESTORE);
    if (g_pinned) glow_place(hwnd, 0);
    SetForegroundWindow(hwnd);
}

// glow_peek shows the hidden widget in its corner without activating it, so
// whatever the user is typing into keeps the keyboard.
static void glow_peek(void *win) {
    if (!win) return;
    HWND hwnd = (HWND)win;
    if (IsWindowVisible(hwnd)) return;
    ShowWindow(hwnd, SW_SHOWNOACTIVATE);
    if (g_pinned) glow_place(hwnd, SWP_SHOWWINDOW);
}

// glow_busy: a full-screen app or game, presentation mode or Windows quiet
// hours. Nothing should pop up then.
static int glow_busy(void) {
    QUERY_USER_NOTIFICATION_STATE st;
    if (SHQueryUserNotificationState(&st) != S_OK) return 0;
    return st == QUNS_BUSY || st == QUNS_RUNNING_D3D_FULL_SCREEN ||
        st == QUNS_PRESENTATION_MODE || st == QUNS_QUIET_TIME;
}

// glow_hide_to_tray tucks the window into the system tray and pops the one-time
// "still running here" balloon. Shared by the close button and the auto-hide
// that fires once the collector starts pushing (see glow_hide / hideToTray).
static void glow_hide_to_tray(HWND hwnd) {
    if (!IsWindowVisible(hwnd)) return; // already in the tray
    ShowWindow(hwnd, SW_HIDE);
    glow_add_tray(hwnd, g_balloonShown ? 0 : 1);
    g_balloonShown = 1;
}

// glow_start_hidden puts a window that should never have been seen (a start
// with the computer) in the tray without the "still running" balloon: nobody
// closed anything, so there is nothing to explain.
static void glow_start_hidden(void *win) {
    if (!win) return;
    ShowWindow((HWND)win, SW_HIDE);
    g_balloonShown = 1;
}

// glow_hide is the void* entry point Go calls to auto-hide to the tray.
static void glow_hide(void *win) {
    if (win) glow_hide_to_tray((HWND)win);
}

static LRESULT CALLBACK glow_wndproc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    switch (msg) {
    case WM_CLOSE:
        // Hide to tray instead of quitting.
        glow_hide_to_tray(hwnd);
        return 0;
    case WM_ENTERSIZEMOVE:
        g_drag = 1;
        break;
    case WM_EXITSIZEMOVE:
        g_drag = 0;
        // Dragged the widget? It stays there, pulled back in if part of it
        // was let go past the screen's edge.
        if (g_pinned) {
            RECT r;
            if (GetWindowRect(hwnd, &r)) {
                g_wantX = r.left;
                g_wantY = r.top;
                g_moved = 1;
                glow_place(hwnd, 0);
            }
        }
        break;
    case WM_DISPLAYCHANGE:
    case WM_SETTINGCHANGE:
    case WM_DPICHANGED: {
        // A game changed the resolution, the taskbar moved or the scaling
        // changed: the webview sizes itself first, then the widget goes back
        // whole on the screen.
        LRESULT res = CallWindowProcW(g_orig, hwnd, msg, wp, lp);
        if (g_pinned && !g_drag && (msg != WM_SETTINGCHANGE || wp == SPI_SETWORKAREA)) glow_place(hwnd, 0);
        return res;
    }
    case GLOW_TRAY_MSG:
        if (LOWORD(lp) == WM_RBUTTONUP || LOWORD(lp) == WM_CONTEXTMENU) {
            POINT pt;
            GetCursorPos(&pt);
            HMENU menu = CreatePopupMenu();
            AppendMenuW(menu, MF_STRING | MF_GRAYED, GLOW_ID_STATUS, g_status);
            AppendMenuW(menu, MF_SEPARATOR, 0, NULL);
            AppendMenuW(menu, MF_STRING, GLOW_ID_OPEN, g_menu[0]);
            AppendMenuW(menu, MF_STRING | (g_hasProfile ? 0 : MF_GRAYED), GLOW_ID_PROFILE, g_menu[1]);
            AppendMenuW(menu, MF_SEPARATOR, 0, NULL);
            if (g_dcHidden) {
                AppendMenuW(menu, MF_STRING, GLOW_ID_SHOW_DC, g_menu[2]);
            } else {
                AppendMenuW(menu, MF_STRING, GLOW_ID_HIDE_HOUR, g_menu[3]);
                AppendMenuW(menu, MF_STRING | (g_inGame ? 0 : MF_GRAYED), GLOW_ID_HIDE_GAME, g_menu[4]);
            }
            AppendMenuW(menu, MF_STRING, g_profHidden ? GLOW_ID_SHOW_PROF : GLOW_ID_HIDE_PROF,
                g_profHidden ? g_menu[5] : g_menu[6]);
            AppendMenuW(menu, MF_SEPARATOR, 0, NULL);
            AppendMenuW(menu, MF_STRING, GLOW_ID_QUIT, g_menu[7]);
            // Required so the menu dismisses on click-away.
            SetForegroundWindow(hwnd);
            TrackPopupMenu(menu, TPM_RIGHTBUTTON, pt.x, pt.y, 0, hwnd, NULL);
            DestroyMenu(menu);
        } else if (LOWORD(lp) == WM_LBUTTONUP || LOWORD(lp) == WM_LBUTTONDBLCLK) {
            glow_restore(hwnd);
        } else if (LOWORD(lp) == (WM_USER + 5)) { // NIN_BALLOONUSERCLICK: the notice was clicked
            glow_restore(hwnd);
            glowTrayBalloon();
        }
        return 0;
    case WM_COMMAND:
        if (LOWORD(wp) == GLOW_ID_OPEN) {
            glow_restore(hwnd);
            return 0;
        }
        if (LOWORD(wp) == GLOW_ID_PROFILE) {
            glowTrayProfile();
            return 0;
        }
        if (LOWORD(wp) == GLOW_ID_HIDE_HOUR) {
            g_dcHidden = 1; // the menu flips now; the next status refresh confirms
            glowTrayHideHour();
            return 0;
        }
        if (LOWORD(wp) == GLOW_ID_HIDE_GAME) {
            g_dcHidden = 1;
            glowTrayHideGame();
            return 0;
        }
        if (LOWORD(wp) == GLOW_ID_SHOW_DC) {
            g_dcHidden = 0;
            glowTrayShowDiscord();
            return 0;
        }
        if (LOWORD(wp) == GLOW_ID_HIDE_PROF) {
            g_profHidden = 1;
            glowTrayHideProfile();
            return 0;
        }
        if (LOWORD(wp) == GLOW_ID_SHOW_PROF) {
            g_profHidden = 0;
            glowTrayShowProfile();
            return 0;
        }
        if (LOWORD(wp) == GLOW_ID_QUIT) {
            glowTrayQuitting();
            glow_del_tray(hwnd);
            DestroyWindow(hwnd); // real close: skips WM_CLOSE, ends the loop
            return 0;
        }
        break;
    case WM_ENDSESSION:
        if (wp) glowEndSession(); // Windows is signing out or shutting down
        break;
    case WM_DESTROY:
        glow_del_tray(hwnd); // make sure the icon never lingers
        break;
    }
    return CallWindowProcW(g_orig, hwnd, msg, wp, lp);
}

// glow_tray_update sets the status line (menu + tooltip), the profile item's
// availability and the alert icon. Called on the GUI thread.
static void glow_tray_update(const wchar_t *line, int alert, int hasProfile, int dcHidden, int inGame, int profHidden) {
    lstrcpynW(g_status, line, 128);
    g_alert = alert;
    g_hasProfile = hasProfile;
    g_dcHidden = dcHidden;
    g_inGame = inGame;
    g_profHidden = profHidden;
    if (!g_trayHwnd) return;
    NOTIFYICONDATAW nid;
    glow_fill(&nid, g_trayHwnd);
    nid.uFlags = NIF_ICON | NIF_TIP;
    nid.hIcon = glow_tray_icon();
    lstrcpynW(nid.szTip, g_status, 128);
    Shell_NotifyIconW(NIM_MODIFY, &nid);
}

// glow_enable_tray subclasses the webview window so closing hides to the tray,
// and gives the window the embedded glow icon (titlebar + Alt-Tab + taskbar).
static void glow_enable_tray(void *win) {
    if (!win || g_orig) return;
    HWND hwnd = (HWND)win;
    HICON ic = glow_app_icon();
    if (ic) {
        SendMessageW(hwnd, WM_SETICON, ICON_SMALL, (LPARAM)ic);
        SendMessageW(hwnd, WM_SETICON, ICON_BIG, (LPARAM)ic);
    }
    g_orig = (WNDPROC)SetWindowLongPtrW(hwnd, GWLP_WNDPROC, (LONG_PTR)glow_wndproc);
    // Keep the tray icon present the whole time (no balloon), whether the window
    // is open or hidden, so the app is always reachable from the tray.
    glow_add_tray(hwnd, 0);
}

// glow_pin shows the small widget in its spot, always on top.
static void glow_pin(void *win) {
    if (!win) return;
    g_pinned = 1;
    glow_place((HWND)win, SWP_SHOWWINDOW);
}

// glow_center puts the window (just made big for the Clips gallery) in the
// middle of the work area, no longer pinned or on top, shrunk to fit a small
// screen. glow_pin takes it back to the widget's spot.
static void glow_center(void *win) {
    if (!win) return;
    HWND hwnd = (HWND)win;
    RECT work, r;
    if (!SystemParametersInfoW(SPI_GETWORKAREA, 0, &work, 0)) return;
    if (!GetWindowRect(hwnd, &r)) return;
    int ww = work.right - work.left, wh = work.bottom - work.top;
    int w = r.right - r.left, h = r.bottom - r.top;
    if (w > ww - 40) w = ww - 40;
    if (h > wh - 40) h = wh - 40;
    g_pinned = 0;
    SetWindowPos(hwnd, HWND_NOTOPMOST, work.left + (ww - w) / 2, work.top + (wh - h) / 2, w, h, SWP_SHOWWINDOW);
    SetForegroundWindow(hwnd);
}
*/
import "C"
import (
	"syscall"
	"unsafe"

	"github.com/glow-moe/glow-collector/internal/lang"
)

// centerWindow puts the window in the middle of the screen (the Clips gallery).
func centerWindow(win unsafe.Pointer) {
	C.glow_center(win)
}

// enableCloseToTray makes the window's close button hide to the system tray
// (with a one-time "still running" balloon) instead of quitting. Right-click
// the tray icon to actually quit. It also assigns the embedded app icon.
func enableCloseToTray(win unsafe.Pointer) {
	trayWords()
	C.glow_enable_tray(win)
}

// pinWidget shows the small widget in its spot, always on top. Called by
// moveBottomRight (window_windows.go).
func pinWidget(win unsafe.Pointer) {
	C.glow_pin(win)
}

// widgetSpot is glow_spot for the tests: where a w x h widget goes in a work
// area (left, top, right, bottom).
func widgetSpot(work [4]int, w, h int, moved bool, wantX, wantY int) (int, int) {
	var x, y, m C.int
	if moved {
		m = 1
	}
	C.glow_spot(C.int(work[0]), C.int(work[1]), C.int(work[2]), C.int(work[3]), C.int(w), C.int(h), m, C.int(wantX), C.int(wantY), &x, &y)
	return int(x), int(y)
}

// hideToTray tucks the window into the system tray (with the "still running"
// balloon), the same as pressing the close button. Fired automatically once the
// collector starts pushing so the widget doesn't sit open on screen.
func hideToTray(win unsafe.Pointer) {
	C.glow_hide(win)
}

// startInTray hides the window at a start with the computer, quietly (no
// balloon): the app just sits in the tray.
func startInTray(win unsafe.Pointer) {
	C.glow_start_hidden(win)
}

// showWindow brings the window back from the tray; same path the tray menu's
// Open item takes.
func showWindow(win unsafe.Pointer) {
	if win != nil {
		C.glow_restore((C.HWND)(win))
	}
}

// peekWindow shows the window for the update prompt without taking focus.
func peekWindow(win unsafe.Pointer) {
	C.glow_peek(win)
}

// userBusy reports a full-screen app, presentation mode or quiet hours.
func userBusy() bool {
	return C.glow_busy() != 0
}

// trayNotify pops a tray notice. Runs on the GUI thread.
func trayNotify(title, text string) {
	t, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	x, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	C.glow_notify((*C.wchar_t)(unsafe.Pointer(t)), (*C.wchar_t)(unsafe.Pointer(x)))
}

// trayMenu is the menu's words, in the order the C side numbers them.
var trayMenu = [...]string{
	"Open glow L!VE",
	"Open my profile",
	"Show on Discord again",
	"Hide on Discord for 1 hour",
	"Hide on Discord until I leave this game",
	"Show on my profile again",
	"Hide from my profile for 1 hour",
	"Quit",
}

// trayWords puts the menu in the app's language.
func trayWords() {
	for i, t := range trayMenu {
		if w, err := syscall.UTF16PtrFromString(lang.T(t)); err == nil {
			C.glow_menu_text(C.int(i), (*C.wchar_t)(unsafe.Pointer(w)))
		}
	}
}

// trayUpdate pushes the status line, tooltip and alert state to the tray.
// Runs on the GUI thread (see watchTray).
func trayUpdate(line string, alert, hasProfile, dcHidden, inGame, profHidden bool) {
	w, err := syscall.UTF16PtrFromString("glow L!VE · " + lang.T(line))
	if err != nil {
		return
	}
	trayWords()
	b := func(v bool) C.int {
		if v {
			return 1
		}
		return 0
	}
	C.glow_tray_update((*C.wchar_t)(unsafe.Pointer(w)), b(alert), b(hasProfile), b(dcHidden), b(inGame), b(profHidden))
}
