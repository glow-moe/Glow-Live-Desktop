//go:build windows

package clips

import (
	"os"
	"sync/atomic"
	"testing"
	"time"
)

var procKeybdEvent = user32.NewProc("keybd_event")

// TestListenKeyLive presses F24 (no app uses it) through Windows: the hook
// fires once for a press held through repeats, and again for the next press.
// Manual only: GLOW_CLIPS_LIVE=1.
func TestListenKeyLive(t *testing.T) {
	if os.Getenv("GLOW_CLIPS_LIVE") != "1" {
		t.Skip("manual")
	}
	var n atomic.Int32
	off, name, err := registerHotkey("F24", func() { n.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	defer off()
	t.Logf("listening for %s", name)
	press := func(up bool) {
		flags := uintptr(0)
		if up {
			flags = 2 // KEYEVENTF_KEYUP
		}
		procKeybdEvent.Call(0x87, 0, flags, 0)
		time.Sleep(60 * time.Millisecond)
	}
	press(false)
	press(false) // auto-repeat while held
	press(false)
	press(true)
	press(false)
	press(true)
	time.Sleep(200 * time.Millisecond)
	if got := n.Load(); got != 2 {
		t.Fatalf("fired %d times, want 2", got)
	}
}
