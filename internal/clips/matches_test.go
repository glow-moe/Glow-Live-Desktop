package clips

import (
	"testing"
	"time"
)

func ids(ms []Match) map[string][]string {
	out := map[string][]string{}
	for _, m := range ms {
		out[m.ID] = m.Clips
	}
	return out
}

func TestGroupMatches(t *testing.T) {
	min := func(n float64) int64 { return int64(n * 60000) }
	now := time.UnixMilli(min(10000))
	n := 7
	known := []Match{
		{ID: "lol-1", Game: "league", Start: min(100), End: min(136), History: true, Champ: "Evelynn", Score: "12/5/4", Result: "win"},
		{ID: "league-seen", Game: "league", Start: min(101.5), End: min(138.5)}, // the same one, as the app saw it
		{ID: "fn-1", Game: "fortnite", Start: min(200), End: min(207.5)},
		{ID: "fn-2", Game: "fortnite", Start: min(207.5), End: min(225), Kills: &n, Result: "win"},
		{ID: "cut", Game: "fortnite", Start: min(300)}, // the PC went off
		{ID: "fn-3", Game: "fortnite", Start: min(400), End: min(420)},
	}
	c := func(id, game, title string, at float64) Clip {
		return Clip{ID: id, Game: game, Title: title, At: min(at), Auto: true}
	}
	got := groupMatches([]Clip{
		c("win", "league", "VICTORY as Evelynn", 138.4), c("k1", "league", "KILL", 104), c("late", "league", "KILL", 140),
		c("f1", "fortnite", "KILL", 207), c("f2", "fortnite", "VICTORY ROYALE", 225.2), c("f3", "fortnite", "KILL", 410),
		c("old1", "league", "DOUBLE KILL as Ahri", 50), c("old2", "league", "KILL as Ahri", 55), c("older", "league", "KILL", 20),
	}, known, now)
	want := map[string][]string{
		"lol-1": {"k1", "win", "late"}, "fn-1": {"f1"}, "fn-2": {"f2"}, "fn-3": {"f3"},
		"t-league-3000000": {"old1", "old2"}, "t-league-1200000": {"older"},
	}
	have := ids(got)
	if len(have) != len(want) {
		t.Fatalf("groups %v", have)
	}
	for id, w := range want {
		h := have[id]
		if len(h) != len(w) {
			t.Fatalf("%s = %v, want %v", id, h, w)
		}
		for i := range w {
			if h[i] != w[i] {
				t.Fatalf("%s = %v, want %v", id, h, w)
			}
		}
	}
	if got[0].ID != "fn-3" {
		t.Fatalf("latest first, got %s", got[0].ID)
	}
	for _, m := range got {
		if m.ID == "lol-1" && m.Cover != "win" || m.ID == "t-league-3000000" && m.Champ != "Ahri" {
			t.Fatalf("%+v", m)
		}
	}
}

func TestFollowMatch(t *testing.T) {
	m := New()
	m.set.On, m.set.Dir = true, t.TempDir()
	at := func(game string, live bool) { m.mu.Lock(); m.allowed, m.game, m.live = true, game, live; m.mu.Unlock() }
	k := func(n int) *int { return &n }
	a, b := time.Now().Add(-30*time.Minute), time.Now().Add(-5*time.Minute)
	at("fortnite", true)
	m.FollowMatch(MatchInfo{Key: "a", Start: a, Kills: k(1)})
	m.FollowMatch(MatchInfo{Key: "a", Start: a, Kills: k(3)})
	m.FollowMatch(MatchInfo{Key: "b", Start: b, Kills: k(0)}) // straight into the next one
	at("fortnite", false)
	m.FollowMatch(MatchInfo{Key: "b", Start: b, Over: true, Kills: k(2), Place: 9})
	all := readMatches(m.LibraryDir())
	if len(all) != 2 || *all[0].Kills != 3 || all[0].End == 0 || *all[1].Kills != 2 || all[1].Place != 9 || all[1].End == 0 {
		t.Fatalf("%+v", all)
	}
	// The game stops answering for a moment: still one match.
	at("league", true)
	m.FollowMatch(MatchInfo{Start: b, Score: "1/0/0"})
	at("league", false)
	m.FollowMatch(MatchInfo{})
	at("league", true)
	m.FollowMatch(MatchInfo{Start: b.Add(2 * time.Second), Score: "2/0/0"})
	all = readMatches(m.LibraryDir())
	if len(all) != 3 || all[2].Score != "2/0/0" && all[1].Score != "2/0/0" {
		t.Fatalf("%+v", all)
	}
	// Turned off: nothing is kept.
	m.set.On = false
	m.FollowMatch(MatchInfo{})
	at("steam", true)
	m.FollowMatch(MatchInfo{})
	if n := len(readMatches(m.LibraryDir())); n != 3 {
		t.Fatalf("%d", n)
	}
}
