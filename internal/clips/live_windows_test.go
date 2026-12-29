//go:build windows

package clips

import (
	"os"
	"testing"
	"time"
)

// TestLiveBuffer records the real screen and sound for a few seconds and saves
// a clip. Only by hand: GLOW_CLIPS_LIVE=1 go test ./internal/clips -run Live -v
func TestLiveBuffer(t *testing.T) {
	if os.Getenv("GLOW_CLIPS_LIVE") != "1" {
		t.Skip("set GLOW_CLIPS_LIVE=1 to record the screen")
	}
	dir := t.TempDir()
	if d := os.Getenv("GLOW_CLIPS_DIR"); d != "" {
		dir = d
	}
	m := New()
	saved := make(chan Clip, 1)
	m.OnSaved(func(c Clip) { saved <- c })
	m.Allow(true)
	m.SetSettings(Settings{On: true, Before: 6, After: 3, Audio: true, Dir: dir, ScreenGames: []string{"league"}})
	m.Game("league", true)
	var st State
	for i := 0; i < 60; i++ {
		if st = m.State(); st.Recording {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !st.Recording {
		t.Fatalf("not recording: %+v", st)
	}
	t.Logf("recording with %s, audio %v", st.Encoder, st.Audio)
	time.Sleep(10 * time.Second)
	m.Moment("PENTA KILL as Akali")
	select {
	case c := <-saved:
		t.Logf("clip %s: %.1fs, %d bytes in %s", c.ID, c.Seconds, c.Bytes, dir)
		if c.Seconds < 6 || c.Bytes < 100_000 {
			t.Fatalf("short clip: %+v", c)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("no clip: %+v", m.State())
	}
	m.Game("", false)
	m.Close()
}
