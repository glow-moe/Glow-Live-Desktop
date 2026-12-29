// Command gui is the glow L!VE desktop app. It renders the embedded kawaii UI in
// a real native window (webview - WebView2 on Windows, WebKitGTK on Linux), no
// browser and no tabs, driving the same League + Forza collectors as the console.
package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	webview "github.com/webview/webview_go"

	"github.com/glow-moe/glow-collector/internal/applog"
	"github.com/glow-moe/glow-collector/internal/autostart"
	"github.com/glow-moe/glow-collector/internal/config"
	"github.com/glow-moe/glow-collector/internal/gui"
	"github.com/glow-moe/glow-collector/internal/install"
	"github.com/glow-moe/glow-collector/internal/lang"
	"github.com/glow-moe/glow-collector/internal/pair"
	"github.com/glow-moe/glow-collector/internal/single"
)

// version is the build label shown on the UI badge. Overridden at build time
// via -ldflags "-X main.version=v1.0" (see build-*.sh + the VERSION file).
var version = "dev"

// trayTerminate is the app's real exit, wired to the webview's Terminate; the
// tray menu's Quit calls it from whichever platform's tray is active.
var trayTerminate func()

// appServer is the running GUI server, for the quit report sent from the
// window procedure when Windows shuts down.
var appServer *gui.Server

// quitHow is how the app is closing: the tray's Quit sets "tray"; anything else
// that ends the window loop stays "other".
var quitHow = "other"

var quitOnce sync.Once

// reportQuit tells glow.moe the app is closing, once, waiting at most a few
// seconds so a dead network never holds the exit up.
func reportQuit(how string) {
	quitOnce.Do(func() {
		if appServer == nil {
			return
		}
		applog.Printf("quit how=%s", how)
		if how == "shutdown" {
			install.NoteShutdown()
		}
		done := make(chan struct{})
		go func() { appServer.ReportLifecycle("quit", "how="+how); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})
}

// launchHow names what started this copy, for the start report: a downloaded
// file handing off to the install (--moved), the relaunch after an update, the
// boot entry (--hidden) or a double-click.
func launchHow(args []string) string {
	has := func(f string) bool {
		for _, a := range args {
			if a == f {
				return true
			}
		}
		return false
	}
	switch {
	case has("--moved"):
		return "download"
	case has("--restarted"):
		return "restart"
	case has("--relaunch"):
		return "update"
	case has("--hidden"):
		return "boot"
	}
	return "manual"
}

func onOff(b bool, on, off string) string {
	if b {
		return on
	}
	return off
}

func main() {
	runtime.LockOSThread() // the GUI must own the main OS thread

	// Settings > Apps > Uninstall runs the launcher with --uninstall.
	for _, a := range os.Args[1:] {
		if a == "--uninstall" {
			quiet := false
			for _, b := range os.Args[1:] {
				quiet = quiet || b == "--quiet"
			}
			install.Uninstall(quiet)
			return
		}
	}

	applog.Enable()
	applog.CatchCrashes()
	pair.Version = version

	// Windows: the launcher, or a downloaded copy installing itself, ends here
	// (see internal/install). What's left runs as the app.
	if install.Launch(version) {
		return
	}
	applog.Printf("start %s how=%s at=%#x", version, launchHow(os.Args[1:]), applog.ExeBase())

	// A post-update relaunch (see internal/update.Relaunch) races the old copy's
	// shutdown; give it a moment to release the single-instance lock first.
	for _, a := range os.Args[1:] {
		if a == "--relaunch" {
			time.Sleep(1500 * time.Millisecond)
		}
	}

	// One copy per user. A second launch is treated as "bring it back": the
	// running copy is asked to show its window, and this one leaves.
	if !single.Acquire() {
		wakeRunningCopy()
		return
	}

	// Windows: a copy run from Downloads moves into its fixed home and hands
	// off to it, so Startup apps and the updater see one clean "glow L!VE.exe".
	if install.Relocate(version) {
		return
	}
	install.MarkHealthy(version)
	install.Register(version)

	cfg, _ := config.Load()
	lang.Use(lang.Pick(cfg.Lang, lang.System()))
	// Keep the OS autostart entry in sync with the setting: writes it on first
	// run (AutoStart defaults on now, so the app launches with the computer),
	// removes it if the user turns it off. Best-effort.
	_ = autostart.Set(cfg.AutoStart)
	// A boot launch carries --hidden (see internal/autostart) so it starts in the
	// tray; a manual double-click has no flag and shows the window.
	startHidden := cfg.StartHidden
	// Opened from a download (a first install, or a test build over the app):
	// always on screen and in front, never only in the tray.
	fromDownload := false
	for _, a := range os.Args[1:] {
		if a == "--hidden" {
			startHidden = true
		}
		if a == "--moved" {
			fromDownload = true
		}
	}
	if fromDownload {
		startHidden = false
	}

	srv := gui.NewServer(cfg, version)
	appServer = srv
	go func() {
		srv.ReportLifecycle("start", fmt.Sprintf("how=%s autostart=%s installed=%s",
			launchHow(os.Args[1:]), onOff(cfg.AutoStart, "on", "off"), onOff(install.Installed(), "yes", "no")))
		// The launcher started this build because the newer one died on start
		// (an antivirus took it, or it crashed before it was up a minute).
		if bad := install.FellBack(); bad != "" {
			srv.ReportLifecycle("update", fmt.Sprintf("%s died on start on this PC, back on %s", bad, version))
		}
	}()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Println("glow L!VE: can't start local server:", err)
		return
	}
	go func() { _ = http.Serve(ln, srv.Handler()) }()
	url := "http://" + ln.Addr().String()
	writeAddrFile(url)

	// Also expose /live.json on a FIXED loopback port so the OBS browser-source
	// URL (glow.moe/<user>/league/overlay?src=local) stays stable across launches -
	// no port to re-copy. Best-effort: if 47100 is busy, the overlay still works
	// via the dynamic port with an explicit ?port=. Same handler; loopback-only.
	if oln, err := net.Listen("tcp", "127.0.0.1:47100"); err == nil {
		go func() { _ = http.Serve(oln, srv.Handler()) }()
	}

	const winW, winH = 340, 440 // small desktop-widget size

	w := webview.New(false)
	defer w.Destroy()
	w.SetTitle("glow L!VE")
	w.SetSize(winW, winH, webview.HintFixed)
	w.Navigate(url)
	trayTerminate = w.Terminate
	// Park it in the bottom-right corner once the GTK loop is up.
	w.Dispatch(func() {
		moveBottomRight(w.Window(), winW, winH)
		enableCloseToTray(w.Window()) // close button hides to tray
		if startHidden {
			// Quietly: a start with the computer shows nothing on screen.
			startInTray(w.Window())
		} else if fromDownload {
			showWindow(w.Window())
		}
	})
	// Auto-tuck into the tray once the collector starts pushing. The server fires
	// this (from an HTTP handler goroutine); marshal it onto the GUI thread.
	srv.SetHideToTray(func() { w.Dispatch(func() { hideToTray(w.Window()) }) })
	// The uninstaller closes the running copy through this.
	srv.SetQuit(func() {
		quitHow = "uninstall"
		w.Dispatch(w.Terminate)
	})
	srv.SetShowWindow(func() { w.Dispatch(func() { showWindow(w.Window()) }) })
	srv.SetDarkTitle(func(on bool) { w.Dispatch(func() { darkTitle(w.Window(), on) }) })
	srv.SetFullWindow(func(on bool) { w.Dispatch(func() { fullWindow(w.Window(), on) }) })
	// Clips: a big window in the middle of the screen, then the corner again.
	const clipsW, clipsH = 1120, 760
	srv.SetClipsWindow(func(big bool) {
		w.Dispatch(func() {
			if big {
				w.SetSize(clipsW, clipsH, webview.HintNone)
				centerWindow(w.Window())
				return
			}
			w.SetSize(winW, winH, webview.HintFixed)
			moveBottomRight(w.Window(), winW, winH)
		})
	})
	srv.SetNotify(func(title, text string) { w.Dispatch(func() { trayNotify(title, text) }) })
	// The update prompt: up in the corner without stealing focus, and not at
	// all while the user is in something full screen.
	srv.SetPeekWindow(func() bool {
		if userBusy() {
			return false
		}
		w.Dispatch(func() { peekWindow(w.Window()) })
		return true
	})
	// Tray status line / tooltip / alert icon, refreshed on the GUI thread.
	watchTray(srv, w.Dispatch)
	w.Run()
	srv.Close()
	reportQuit(quitHow)
}

// addrFilePath is where the running copy leaves its local GUI address.
func addrFilePath() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "glow-collector", "gui.addr")
}

func writeAddrFile(url string) {
	if p := addrFilePath(); p != "" {
		_ = os.WriteFile(p, []byte(url), 0o600)
	}
}

// wakeRunningCopy asks the copy that holds the lock to show its window, so a
// double-click on the launcher behaves like "open it", not like an error.
func wakeRunningCopy() {
	p := addrFilePath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	c := &http.Client{Timeout: 2 * time.Second}
	_, _ = c.Post(strings.TrimSpace(string(b))+"/api/show", "", nil)
}
