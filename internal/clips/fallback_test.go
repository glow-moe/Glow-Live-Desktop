package clips

import (
	"testing"
	"time"
)

const qsv = "Intel Quick Sync"

func TestACrashingEncoderGivesWay(t *testing.T) {
	var g crashGuard
	if w := g.died(qsv, true, 2*time.Second, "[h264_qsv] Error during encoding"); w > 5*time.Second || g.bad[qsv] {
		t.Fatalf("one crash: wait %v, bad %v", w, g.bad)
	}
	if w := g.died(qsv, true, 2*time.Second, ""); w > 5*time.Second || !g.bad[qsv] || g.mute {
		t.Fatalf("two crashes: wait %v, %+v", w, g)
	}
}

func TestSoundGoesOnlyWhenTheCPUCrashesToo(t *testing.T) {
	g := crashGuard{bad: map[string]bool{qsv: true}}
	g.died(cpuEncoder, true, time.Second, "")
	if g.mute {
		t.Fatal("muted after one crash")
	}
	if w := g.died(cpuEncoder, true, time.Second, ""); !g.mute || g.bad[qsv] || w > 5*time.Second {
		t.Fatalf("wait %v, %+v: the sound goes and the GPU is tried again", w, g)
	}
	// Still crashing with no sound: a long break, not a loop.
	g.died(cpuEncoder, false, time.Second, "")
	if w := g.died(cpuEncoder, false, time.Second, ""); w < time.Minute {
		t.Fatalf("wait %v", w)
	}
}

func TestALostScreenOrALateCrashKeepsTheEncoder(t *testing.T) {
	var g crashGuard
	for range 5 {
		g.died(qsv, true, 2*time.Second, "[Parsed_ddagrab_0 @ 0] AcquireNextFrame failed: 887a0026")
		g.died(qsv, true, 10*time.Minute, "Error during encoding")
	}
	if g.bad[qsv] || g.mute {
		t.Fatalf("%+v", g)
	}
}

type deadRec struct {
	fakeRec
	enc string
}

func (d deadRec) alive() bool     { return false }
func (d deadRec) encoder() string { return d.enc }
func (d deadRec) detail() string  { return "boom" }

// The whole loop as the app runs it: the buffer dies right after starting.
func TestApplyCountsADeadRecorder(t *testing.T) {
	if !Supported() {
		t.Skip("records on Windows only")
	}
	m := New()
	m.allowed, m.set = true, Settings{On: true}
	for range crashTries {
		m.rec, m.recAt = deadRec{enc: qsv}, time.Now().Add(-time.Second)
		m.starting = true // nothing real starts here
		m.live = true
		m.apply()
		if m.rec != nil {
			t.Fatal("kept a dead recorder")
		}
	}
	if !m.guard.bad[qsv] {
		t.Fatalf("%+v", m.guard)
	}
}
