package clips

import (
	"reflect"
	"testing"
	"time"
)

func samples(from time.Time, n int, pid uint32, full bool) []focusSample {
	out := make([]focusSample, n)
	for i := range out {
		out[i] = focusSample{at: from.Add(time.Duration(i) * time.Second), pid: pid, full: full}
	}
	return out
}

func TestCleanSpan(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	from, to, at := t0.Add(5*time.Second), t0.Add(30*time.Second), t0.Add(20*time.Second)
	game := samples(t0, 40, 42, true)
	if !cleanSpan(game, from, to, at) {
		t.Fatal("the game in front the whole time should be clean")
	}
	alt := append([]focusSample{}, game...)
	alt[12] = focusSample{at: alt[12].at, pid: 7, full: false} // an alt-tab in the middle
	if cleanSpan(alt, from, to, at) {
		t.Fatal("an alt-tab inside the clip must not be clean")
	}
	alt[12] = focusSample{at: alt[12].at, pid: 42, full: false} // the game went windowed
	if cleanSpan(alt, from, to, at) {
		t.Fatal("a windowed game must not be clean")
	}
	early := append([]focusSample{}, game...)
	early[1] = focusSample{at: early[1].at, pid: 7, full: true} // before the clip starts
	if !cleanSpan(early, from, to, at) {
		t.Fatal("something in front before the clip shouldn't matter")
	}
	if cleanSpan(game[25:], from, to, at) {
		t.Fatal("missing samples (the buffer just started) must not be clean")
	}
	if cleanSpan(samples(t0, 40, 0, true), from, to, at) {
		t.Fatal("no window in front must not be clean")
	}
}

func TestMomentScore(t *testing.T) {
	order := []string{"PENTA KILL as Akali", "ACE on Mirage", "BARON STEAL as Lee Sin", "ACE as Akali", "Something else"}
	for i := 1; i < len(order); i++ {
		if momentScore(order[i-1]) < momentScore(order[i]) {
			t.Errorf("%q should rank at least as high as %q", order[i-1], order[i])
		}
	}
	if momentScore("VICTORY ROYALE") != momentScore("PENTA KILL") {
		t.Error("a Victory Royale ranks with a penta")
	}
	if momentKind("ACE on Mirage") == momentKind("ACE as Akali") {
		t.Error("a CS2 ace and a League ace are different kinds")
	}
}

func TestPickAuto(t *testing.T) {
	now := time.Date(2026, 12, 15, 23, 0, 0, 0, time.UTC)
	c := func(id, title string, ago time.Duration, clean bool) autoCand {
		return autoCand{ID: id, Title: title, At: now.Add(-ago), Clean: clean}
	}
	// Three aces in one evening: the penta wins its own run, one ace goes.
	cands := []autoCand{
		c("a1", "ACE as Akali", 3*time.Hour, true),
		c("a2", "ACE as Akali", 2*time.Hour, true),
		c("p1", "PENTA KILL as Akali", 90*time.Minute, true),
		c("d1", "ACE as Ahri", time.Hour, false), // not clean
		c("v1", "VICTORY ROYALE", 30*time.Minute, true),
	}
	got := pickAuto(cands, nil, 3, now)
	if want := []string{"a1", "p1", "v1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("pick = %v, want %v", got, want)
	}
	// A daily limit of 2 keeps the best two.
	if got := pickAuto(cands, nil, 2, now); !reflect.DeepEqual(got, []string{"p1", "v1"}) {
		t.Fatalf("limit 2: %v", got)
	}
	// One sent today already: room for two more, and its kind is done for the day.
	sent := []autoCand{c("s1", "VICTORY ROYALE", 4*time.Hour, true)}
	if got := pickAuto(cands, sent, 3, now); !reflect.DeepEqual(got, []string{"a1", "p1"}) {
		t.Fatalf("with one sent: %v", got)
	}
	// Four League aces in a day: one goes, the rest stay on this PC.
	aces := []autoCand{
		c("x1", "ACE as Akali", 20*time.Hour, true),
		c("x2", "ACE as Ahri", 12*time.Hour, true),
		c("x3", "ACE as Akali", 5*time.Hour, true),
		c("x4", "ACE as Yone", time.Hour, true),
	}
	if got := pickAuto(aces, nil, 3, now); !reflect.DeepEqual(got, []string{"x1"}) {
		t.Fatalf("four aces: %v", got)
	}
	if got := pickAuto(aces[2:], []autoCand{c("x1", "ACE as Akali", 20*time.Hour, true)}, 3, now); got != nil {
		t.Fatalf("an ace went today, another went too: %v", got)
	}
	// The next day's ace goes again.
	if got := pickAuto([]autoCand{c("y1", "ACE as Akali", time.Hour, true)}, []autoCand{c("x1", "ACE as Akali", 25*time.Hour, true)}, 3, now); !reflect.DeepEqual(got, []string{"y1"}) {
		t.Fatalf("next day's ace: %v", got)
	}

	// The day's posts all went.
	full := []autoCand{c("s1", "A", time.Hour, true), c("s2", "B", 2*time.Hour, true), c("s3", "C", 3*time.Hour, true)}
	if got := pickAuto(cands, full, 3, now); got != nil {
		t.Fatalf("no room: %v", got)
	}
	// Yesterday's sends don't count, last week's clips don't go.
	old := []autoCand{c("o1", "PENTA KILL", 26*time.Hour, true)}
	if got := pickAuto(old, []autoCand{c("s9", "X", 30*time.Hour, true)}, 1, now); got != nil {
		t.Fatalf("a day-old clip went: %v", got)
	}
}

// Wins and achievements are clips kept on the PC, never auto-posted (27.1).
func TestWinsAndAchievementsStayHome(t *testing.T) {
	for _, title := range []string{"VICTORY as Ahri", "VICTORY on Dust II 13-9", "ACHIEVEMENT: And Stay Out!", "ACHIEVEMENT: Steal the Ace"} {
		if momentScore(title) >= autoMin {
			t.Errorf("%q would auto-post (score %d)", title, momentScore(title))
		}
	}
	if momentScore("VICTORY ROYALE") < autoMin || momentKind("VICTORY ROYALE") == momentKind("VICTORY as Ahri") {
		t.Error("a Victory Royale is still the big one")
	}
	if momentScore("QUADRA KILL as Ahri") <= momentScore("VICTORY as Ahri") {
		t.Error("a quadra that ended the game names the clip")
	}
	if !isWin("VICTORY as Ahri") || isWin("VICTORY ROYALE") || isWin("ACE as Ahri") {
		t.Error("isWin")
	}
}
