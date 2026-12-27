package clips

import (
	"os"
	"testing"
	"time"
)

// killManager is a manager whose clip is still recording, so save() only
// changes what's pending.
func killManager(title string, ago time.Duration) *Manager {
	m := New()
	m.rec = fakeRec{}
	m.set.Kills, m.set.Before, m.set.After, m.set.KeySec = true, 20, 8, 15
	at := time.Now().Add(-ago)
	m.pending = &pendingSave{title: title, auto: true, small: smallKill(title), at: at, first: at.Add(-8 * time.Second), end: time.Now().Add(3 * time.Second)}
	return m
}

func TestSmallKill(t *testing.T) {
	for _, s := range []string{"KILL as Ahri", "2K on Mirage", "KILL on Ascent"} {
		if !smallKill(s) || momentScore(s) >= autoMin {
			t.Errorf("%q: small %v score %d", s, smallKill(s), momentScore(s))
		}
	}
	for _, s := range []string{"", "DOUBLE KILL as Ahri", "PENTA KILL as Ahri", "3K on Mirage", "ULTRA KILL as Pudge", "ACHIEVEMENT: Kill Bill"} {
		if smallKill(s) {
			t.Errorf("%q is small", s)
		}
	}
}

func TestKillBecomesABigPlay(t *testing.T) {
	m := killManager("KILL as Ahri", 5*time.Second)
	m.Moment("DOUBLE KILL as Ahri")
	p := m.pending
	if p.title != "DOUBLE KILL as Ahri" || p.small || !p.auto {
		t.Fatalf("%+v", p)
	}
	if lead := p.at.Sub(p.first); lead != 20*time.Second {
		t.Fatalf("lead %s", lead)
	}
	m.Moment("KILL as Ahri")
	if p.title != "DOUBLE KILL as Ahri" || p.small {
		t.Fatalf("a kill renamed it: %+v", p)
	}
}

// A penta at the end of a long run keeps its own seconds, under a minute.
func TestLongRunKeepsTheBigPlayWhole(t *testing.T) {
	m := killManager("KILL as Ahri", 50*time.Second)
	m.Moment("PENTA KILL as Ahri")
	p := m.pending
	if left := time.Until(p.end); left < 7*time.Second {
		t.Fatalf("only %s after the penta", left)
	}
	if n := p.end.Sub(p.first); n > maxClipSec*time.Second {
		t.Fatalf("%s long", n)
	}
}

func TestClipKeyTakesAKillsClip(t *testing.T) {
	m := killManager("KILL as Ahri", 2*time.Second)
	m.SaveNow()
	m.Moment("KILL as Ahri")
	if p := m.pending; p.small || p.auto || p.title != "" {
		t.Fatalf("%+v", p)
	}
}

func TestKillsOffSavesNone(t *testing.T) {
	m := killManager("", 0)
	m.pending, m.set.Kills = nil, false
	if m.save("KILL as Ahri", true, time.Now()) || m.pending != nil {
		t.Fatal("saved a kill with it off")
	}
}

// A full folder lets the single kills go before an older penta.
func TestPruneTakesKillsFirst(t *testing.T) {
	dir := t.TempDir()
	if err := ensureSideDir(dir); err != nil {
		t.Fatal(err)
	}
	put := func(id, title string, at int64) {
		if err := os.WriteFile(mediaFile(dir, id, ""), make([]byte, 1000), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := writeMeta(dir, id, clipMeta{Title: title, Game: "league", At: at, Auto: true}); err != nil {
			t.Fatal(err)
		}
	}
	put("a", "PENTA KILL as Ahri", 1000)
	put("b", "KILL as Ahri", 2000)
	put("c", "KILL as Ahri", 3000)
	put("d", "DOUBLE KILL as Ahri", 4000)
	prune(dir, 2500)
	left := map[string]bool{}
	for _, c := range list(dir) {
		left[c.Title] = true
	}
	if len(left) != 2 || !left["PENTA KILL as Ahri"] || !left["DOUBLE KILL as Ahri"] {
		t.Fatalf("left %v", left)
	}
}

// Fortnite's eliminations come some seconds late, a few at once: one clip,
// around when they happened.
func TestLateKillsAreOneClip(t *testing.T) {
	m := killManager("", 0)
	m.pending = nil
	at := time.Now().Add(-25 * time.Second)
	m.MomentAt("KILL", at)
	m.MomentAt("DOUBLE KILL", at.Add(4*time.Second))
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pending
	if p == nil {
		t.Fatal("the first was written before the second joined it")
	}
	if p.title != "DOUBLE KILL" || p.small || !p.first.Equal(at.Add(-20*time.Second)) || !p.end.Equal(at.Add(12*time.Second)) {
		t.Fatalf("%+v", p)
	}
}
