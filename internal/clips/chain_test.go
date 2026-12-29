package clips

import (
	"testing"
	"time"
)

// waitingManager's clip ended some seconds ago and waits for the next kill.
func waitingManager(title string, ended, lead time.Duration) *Manager {
	m := killManager(title, 0)
	m.game, m.live = "league", true
	p := m.pending
	p.end = time.Now().Add(-ended)
	p.at = p.end.Add(-8 * time.Second)
	p.first = p.at.Add(-lead)
	p.chain = p.at.Add(chainWait("league", title))
	return m
}

func TestChainWait(t *testing.T) {
	for title, want := range map[string]time.Duration{
		"KILL as Ahri": chainNext, "DOUBLE KILL as Ahri": chainNext, "TRIPLE KILL as Ahri": chainNext,
		"QUADRA KILL as Ahri": chainPenta, "PENTA KILL as Ahri": 0, "VICTORY as Ahri": 0, "ACE as Ahri": 0, "": 0,
	} {
		if got := chainWait("league", title); got != want {
			t.Errorf("%q: %s, want %s", title, got, want)
		}
	}
	if chainWait("fortnite", "DOUBLE KILL") != 0 {
		t.Error("only League's kills are timed like this")
	}
}

// The fifth comes 25 seconds after the quadra: still one clip, named PENTA.
func TestSlowPentaIsOneClip(t *testing.T) {
	m := waitingManager("QUADRA KILL as Akali", 17*time.Second, 30*time.Second)
	p := m.pending
	m.Moment("PENTA KILL as Akali")
	m.Moment("KILL as Akali") // the same kill, told right after
	if m.pending != p || p.title != "PENTA KILL as Akali" || p.small || !p.chain.IsZero() {
		t.Fatalf("%+v", p)
	}
	if left := time.Until(p.end); left < 7*time.Second {
		t.Fatalf("only %s after the penta", left)
	}
	if n := p.end.Sub(p.first); n > (maxClipSec+1)*time.Second {
		t.Fatalf("%s long", n)
	}
}

// Nothing more came: the clip ends where it would have without the wait.
func TestWaitIsNotInTheClip(t *testing.T) {
	m := killManager("", 0)
	m.pending, m.game, m.live = nil, "league", true
	m.Moment("QUADRA KILL as Akali")
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pending
	if d := p.end.Sub(p.at); d != 8*time.Second {
		t.Fatalf("ends %s after the kill", d)
	}
	if d := p.chain.Sub(p.at); d != chainPenta {
		t.Fatalf("waits %s", d)
	}
}

// A win while a quadra waits is its own clip, and so is a key press that no
// longer fits; one that fits joins.
func TestOtherPlaysDontJoinAWaitingClip(t *testing.T) {
	m := waitingManager("QUADRA KILL as Akali", 10*time.Second, 20*time.Second)
	old := m.pending
	m.Moment("VICTORY as Akali")
	m.mu.Lock()
	if !old.apart || m.pending == nil || m.pending == old || m.pending.title != "VICTORY as Akali" || old.title != "QUADRA KILL as Akali" {
		t.Fatalf("%+v\n%+v", old, m.pending)
	}
	m.mu.Unlock()

	m = waitingManager("QUADRA KILL as Akali", 10*time.Second, 50*time.Second)
	old = m.pending
	m.SaveNow()
	m.mu.Lock()
	if !old.apart || m.pending == nil || m.pending.auto {
		t.Fatalf("%+v", m.pending)
	}
	m.mu.Unlock()

	m = waitingManager("DOUBLE KILL as Akali", 2*time.Second, 20*time.Second)
	old = m.pending
	m.SaveNow()
	if m.pending != old {
		t.Fatal("the key made a second clip of the same seconds")
	}
}

// The game ending doesn't leave the clip waiting.
func TestGameOverEndsTheWait(t *testing.T) {
	m := waitingManager("QUADRA KILL as Akali", time.Second, 20*time.Second)
	p := m.pending
	m.live = false
	done := make(chan struct{})
	go func() { m.finish(fakeRec{}, p); close(done) }()
	for range 30 {
		m.mu.Lock()
		gone := m.pending == nil
		m.mu.Unlock()
		if gone {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("still waiting")
}

// Kill times from a real game (12-29): 9.9 seconds between the first two of a
// penta. Told as they came, it's one clip.
func TestRealSlowPenta(t *testing.T) {
	m := killManager("", 0)
	m.pending, m.game, m.live = nil, "league", true
	base := time.Now()
	for _, k := range []struct {
		at    float64
		title string
	}{{0, "KILL"}, {9.888, "DOUBLE KILL"}, {12.962, "TRIPLE KILL"}, {21.384, "QUADRA KILL"}, {23.392, "PENTA KILL"}} {
		at := base.Add(time.Duration(k.at * float64(time.Second)))
		m.mu.Lock()
		if p := m.pending; p != nil && at.After(p.end) && at.After(p.chain) {
			t.Fatalf("%s: the clip was written %s before", k.title, at.Sub(p.end))
		}
		m.mu.Unlock()
		m.MomentAt(k.title+" as Akali", at)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pending
	if p.title != "PENTA KILL as Akali" || p.first.After(base) || p.end.Sub(p.first) > maxClipSec*time.Second {
		t.Fatalf("%+v", p)
	}
}
