//go:build windows

package clips

import (
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/glow-moe/glow-collector/internal/proc"
)

// TestLiveWindow records one window through its whole life. By hand:
// GLOW_CLIPS_PID=<a window's process> GLOW_CLIPS_CMD=<file it takes orders
// from: min, restore, big, quit> GLOW_CLIPS_DIR=<where clips go>.
func TestLiveWindow(t *testing.T) {
	pid, _ := strconv.Atoi(os.Getenv("GLOW_CLIPS_PID"))
	cmd := os.Getenv("GLOW_CLIPS_CMD")
	if pid == 0 || cmd == "" {
		t.Skip("set GLOW_CLIPS_PID and GLOW_CLIPS_CMD")
	}
	tell := func(s string) { _ = os.WriteFile(cmd, []byte(s), 0o644) }
	m := New()
	saved := make(chan Clip, 4)
	m.OnSaved(func(c Clip) { saved <- c })
	m.SetSettings(Settings{On: true, Before: 5, After: 2, Audio: true, KeySec: 6, Dir: os.Getenv("GLOW_CLIPS_DIR"), Quality: os.Getenv("GLOW_CLIPS_QUALITY")})
	m.SetTarget(proc.Target{Key: "fullscreen", PID: uint32(pid)})
	tick := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			m.Follow(true, "fullscreen", "Test Game", true)
		}
	}
	wait := func(on bool) {
		for i := 0; i < 80; i++ {
			tick(500 * time.Millisecond)
			if m.State().Recording == on {
				return
			}
		}
		t.Fatalf("recording never became %v: %+v", on, m.State())
	}
	clip := func(what string) {
		if !m.SaveNow() {
			t.Fatalf("%s: nothing to save", what)
		}
		select {
		case c := <-saved:
			t.Logf("%s: %s %.1f s, %d KB", what, c.ID, c.Seconds, c.Bytes>>10)
		case <-time.After(25 * time.Second):
			t.Fatalf("%s: no clip: %+v", what, m.State())
		}
	}
	wait(true)
	tick(10 * time.Second)
	clip("open")
	tell("min")
	tick(3 * time.Second)
	clip("minimized")
	tell("restore")
	tick(9 * time.Second)
	clip("back")
	tell("big")
	time.Sleep(2 * time.Second)
	wait(true)
	tick(12 * time.Second)
	clip("bigger")
	tell("quit")
	wait(false)
	m.Close()
}

// TestFindGame says which window a game's is (nothing is recorded):
// GLOW_FIND=splitcraft go test ./internal/clips -run FindGame -v
func TestFindGame(t *testing.T) {
	key := os.Getenv("GLOW_FIND")
	if key == "" {
		t.Skip("set GLOW_FIND to a game's key")
	}
	w, ok := proc.GameWindow(proc.Target{Key: key})
	t.Logf("%s: %v %+v", key, ok, w)
}
