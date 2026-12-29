package gui

import (
	"encoding/json"
	"testing"
	"time"
)

func answer(t *testing.T, s string) badgeAnswer {
	t.Helper()
	var a badgeAnswer
	if err := json.Unmarshal([]byte(s), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestBadgeWatch(t *testing.T) {
	var w badgeWatch
	now := time.Date(2026, 12, 29, 17, 24, 30, 0, time.UTC)
	if !w.due(1, now) {
		t.Fatal("a new game isn't asked about")
	}
	a := answer(t, `{"on":true,"every":6,"badges":[{"id":"3","name":"100 Jump","ago":1000},{"id":"2","name":"Welcome!","ago":21000}]}`)
	got := w.take(a, time.Time{}, now)
	if len(got) != 2 || got[0].title != "BADGE: Welcome!" || !got[0].at.Equal(now.Add(-21*time.Second)) || got[1].title != "BADGE: 100 Jump" {
		t.Fatalf("clips = %v", got)
	}
	if w.due(1, now.Add(5*time.Second)) || !w.due(1, now.Add(6*time.Second)) {
		t.Error("the next look isn't 6 s later")
	}
	if again := w.take(a, time.Time{}, now.Add(6*time.Second)); len(again) != 0 {
		t.Errorf("the same badges twice: %v", again)
	}
	// The badge for coming in isn't a clip, the one after it is.
	var in badgeWatch
	if got := in.take(a, now.Add(-21500*time.Millisecond), now); len(got) != 1 || got[0].title != "BADGE: 100 Jump" {
		t.Errorf("after joining: %v", got)
	}
	// Not signed in: a long wait here, but the next game is asked about at once.
	w.take(answer(t, `{"on":false,"every":600,"badges":[]}`), time.Time{}, now)
	if w.due(1, now.Add(time.Minute)) || !w.due(2, now.Add(time.Minute)) {
		t.Error("the wait doesn't follow the game")
	}
}
