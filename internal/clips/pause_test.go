package clips

import (
	"testing"
	"time"
)

type liveRec struct {
	fakeRec
	stopped *bool
}

func (l liveRec) alive() bool     { return true }
func (l liveRec) stop()           { *l.stopped = true }
func (l liveRec) encoder() string { return cpuEncoder }

// glow.moe pauses recording mid-game: the buffer stops at once, nothing new
// starts, and the window says why.
func TestPauseStopsTheRecorder(t *testing.T) {
	if !Supported() {
		t.Skip("records on Windows only")
	}
	stopped := false
	m := New()
	m.allowed, m.live, m.set = true, true, Settings{On: true}
	m.rec, m.recAt = liveRec{stopped: &stopped}, time.Now()
	m.Pause(false, "")
	if stopped || m.rec == nil {
		t.Fatal("stopped without a pause")
	}
	m.Pause(true, " Back soon! ")
	if !stopped || m.rec != nil {
		t.Fatal("still recording")
	}
	m.apply()
	if m.rec != nil || m.starting {
		t.Fatal("started again while paused")
	}
	if s := m.State(); !s.Paused || s.PauseNote != "Back soon!" || !s.Allowed {
		t.Fatalf("%+v", s)
	}
}

// The site's own words win when it paused posting.
func TestStartErrorSaysTheNote(t *testing.T) {
	if got := startError(409, "paused", &Quota{Paused: true, Note: "Clips are under maintenance."}); got != "Clips are under maintenance." {
		t.Fatal(got)
	}
}
