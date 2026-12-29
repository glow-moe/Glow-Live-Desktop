package clips

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
	"github.com/glow-moe/glow-collector/internal/proc"
)

// Clips record the game's window and nothing else (Sam 12-29): no desktop, no
// chat or browser next to the game or over it. A game whose window can't be
// recorded isn't recorded at all, unless the member says its whole screen is
// fine (Settings.ScreenGames).

const (
	windowRetry = 2 * time.Second  // looking for the game's window again
	stillTries  = 3                // times an open window may give no picture before it's called unable
	minimizedIn = 30 * time.Second // minimized this long: the buffer stops until it's back
	stillFor    = 2 * time.Minute  // no new picture this long: the buffer starts over
	resizedFor  = 3                // seconds a new size must hold before the buffer follows it
	blackTries  = 3
	blackFrom   = 40 * time.Second
	blackEvery  = 30 * time.Second
)

// errStill: the window gave no picture while it was tried (it isn't drawing).
var errStill = errors.New("the game's window isn't drawing yet")

// errLocked: Windows keeps the lock screen and its prompts to itself.
var errLocked = errors.New("Windows isn't letting the screen be recorded right now (locked or on a sign-in screen)")

func isLocked(err error) bool { return errors.Is(err, errLocked) }

// SetTarget says which window is the game's. Before Follow, every tick.
func (m *Manager) SetTarget(t proc.Target) {
	m.mu.Lock()
	m.target = t
	m.mu.Unlock()
}

// screenOKLocked: the member said this game's whole screen may be recorded.
func (m *Manager) screenOKLocked() bool {
	g := m.clipGameLocked()
	for _, s := range m.set.ScreenGames {
		if strings.EqualFold(s, g) {
			return true
		}
	}
	return false
}

// unableLocked: this game's window can't be recorded. Said once a game; the
// app's Clips page has the choice.
func (m *Manager) unableLocked(why string) {
	g := m.clipGameLocked()
	if m.unable == g {
		return
	}
	m.unable = g
	applog.Printf("clips: %s can't be recorded by its window: %s", g, why)
	if m.set.Toast {
		go showToast("Clips are off in this game", "Open glow L!VE to see why")
	}
}

// watchWindow keeps the buffer on the game being played, once a second.
func (m *Manager) watchWindow(rec recorder, w *windowWatch) {
	m.mu.Lock()
	target, live, screenOK := m.target, m.live, m.screenOKLocked()
	m.mu.Unlock()
	why := ""
	switch {
	case live && (w.win == nil) != screenOK:
		why = "another game is on"
	case w.win == nil:
		return
	case live && target != w.target:
		// Often the same game told better ("pc", then SplitCraft).
		if win, ok := proc.GameWindow(target); ok && win.HWND == w.win.HWND {
			w.target = target
		} else {
			why = "another game is on"
		}
	}
	if why == "" {
		now, ok := proc.WindowNow(w.win.HWND)
		why = w.step(now, ok, newestPiece(rec.ringDir()), time.Now())
	}
	m.mu.Lock()
	if m.rec != rec || m.pending != nil || m.saving > 0 {
		m.mu.Unlock()
		return
	}
	if why == "" {
		m.mu.Unlock()
		return
	}
	m.rec.stop()
	m.rec = nil
	m.retryAt = time.Now().Add(windowRetry)
	m.mu.Unlock()
	applog.Printf("clips: buffer off, %s", why)
	time.AfterFunc(windowRetry+100*time.Millisecond, m.apply)
}

// windowWatch is what's been seen of the window this buffer records.
type windowWatch struct {
	win     *proc.Window // nil: the whole screen
	target  proc.Target
	began   time.Time
	minAt   time.Time
	resized int
	lastW   int
	lastH   int
}

// sameSize: the window is as big as the recorded one, give or take sizeSlack.
// VALORANT goes from 1080 to 1079 pixels and back when the member looks at
// another window; the capture scales to its own size anyway, and starting over
// would lose the seconds before.
func sameSize(a, b proc.Window) bool {
	near := func(x, y int) bool { return x-y <= sizeSlack && y-x <= sizeSlack }
	return near(a.W, b.W) && near(a.H, b.H)
}

const sizeSlack = 2

// step says why the buffer should stop, "" while it's fine.
func (w *windowWatch) step(now proc.Window, open bool, piece, at time.Time) string {
	if !open {
		return "the game's window closed"
	}
	if now.Min {
		if w.minAt.IsZero() {
			w.minAt = at
		}
		w.resized = 0
		if at.Sub(w.minAt) >= minimizedIn {
			return "the game is minimized"
		}
		return ""
	}
	w.minAt = time.Time{}
	if sameSize(now, *w.win) {
		w.resized = 0
	} else {
		if now.W != w.lastW || now.H != w.lastH {
			w.resized = 0
		}
		w.resized++
		w.lastW, w.lastH = now.W, now.H
		if w.resized >= resizedFor && now.W > 0 && now.H > 0 {
			return "the game's window changed size"
		}
	}
	if piece.Before(w.began) {
		piece = w.began
	}
	if at.Sub(piece) >= stillFor {
		return "the game's window stopped drawing"
	}
	return ""
}

// newestPiece is when the buffer last finished a piece.
func newestPiece(ring string) time.Time {
	files := ringFiles(ring)
	if len(files) == 0 {
		return time.Time{}
	}
	return files[len(files)-1].mod
}

// watchBlack looks at a small copy of the picture a few times after the start:
// some games hand Windows a black window. Black every time while the game is
// in front means there's nothing to clip.
func (m *Manager) watchBlack(rec recorder, win proc.Window) {
	time.Sleep(blackFrom)
	for black := 0; ; time.Sleep(blackEvery) {
		m.mu.Lock()
		on := m.rec == rec && rec.alive()
		m.mu.Unlock()
		if !on {
			return
		}
		if pid, _ := sampleFocus(); pid != win.PID {
			continue
		}
		dark, ok := blackPiece(rec.ringDir())
		if !ok {
			continue
		}
		if !dark {
			return
		}
		if black++; black < blackTries {
			continue
		}
		m.mu.Lock()
		if m.rec == rec {
			m.black = m.clipGameLocked()
			m.unableLocked("the picture is black")
			if m.pending == nil && m.saving == 0 {
				m.rec.stop()
				m.rec = nil
			}
		}
		m.mu.Unlock()
		return
	}
}

// blackPiece: the last finished piece of the buffer is black all over.
func blackPiece(ring string) (dark, ok bool) {
	ff := FindFFmpeg()
	files := ringFiles(ring)
	if ff == "" || len(files) < 2 {
		return false, false
	}
	work, err := os.MkdirTemp("", "glow-look-")
	if err != nil {
		return false, false
	}
	defer os.RemoveAll(work)
	src, out := filepath.Join(work, "a.ts"), filepath.Join(work, "a.gray")
	if copyFile(files[len(files)-2].path, src) != nil {
		return false, false
	}
	_, _ = run(ff, "-hide_banner", "-loglevel", "error", "-y", "-i", src, "-an", "-frames:v", "1", "-vf", "scale=64:36:flags=area,format=gray", "-f", "rawvideo", out)
	b, err := os.ReadFile(out)
	if err != nil || len(b) == 0 {
		return false, false
	}
	return allDark(b), true
}

// allDark: no spot brighter than video black and a little noise.
func allDark(gray []byte) bool {
	for _, v := range gray {
		if v > 12 {
			return false
		}
	}
	return true
}

var (
	grabMu   sync.Mutex
	grabKnow = map[string]bool{}
)

// grabsWindows: this ffmpeg can record a single window. Asked
// once for each one.
func grabsWindows(ff string) bool {
	grabMu.Lock()
	defer grabMu.Unlock()
	ok, asked := grabKnow[ff]
	if !asked {
		b, _ := run(ff, "-hide_banner", "-filters")
		ok = strings.Contains(string(b), " gfxcapture ") || !Supported()
		grabKnow[ff] = ok
		if !ok {
			applog.Printf("clips: the ffmpeg on this PC can't record a window, getting our own")
		}
	}
	return ok
}
