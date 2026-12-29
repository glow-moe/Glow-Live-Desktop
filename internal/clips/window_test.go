package clips

import (
	"testing"
	"time"

	"github.com/glow-moe/glow-collector/internal/proc"
)

func TestWindowWatch(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	game := proc.Window{HWND: 7, PID: 9, W: 1920, H: 1009}
	start := func() *windowWatch { return &windowWatch{win: &game, began: t0} }

	w := start()
	for s := 1; s < 300; s++ {
		if why := w.step(game, true, at(s-1), at(s)); why != "" {
			t.Fatalf("stopped a good buffer at %d s: %s", s, why)
		}
	}
	if w.step(proc.Window{}, false, at(300), at(300)) == "" {
		t.Fatal("a closed window goes on")
	}

	// Minimized: a quick look elsewhere keeps the buffer, a long one doesn't.
	w = start()
	min := game
	min.Min, min.W, min.H = true, 0, 0
	stopped := 0
	for s := 1; s < 60 && stopped == 0; s++ {
		if w.step(min, true, t0, at(s)) != "" {
			stopped = s
		}
	}
	if stopped != 31 {
		t.Fatalf("minimized: stopped at %d s", stopped)
	}

	// Dragging the window bigger: only once it holds still.
	w = start()
	big := game
	for s := 1; s < 10; s++ {
		big.W = 1000 + s
		if why := w.step(big, true, at(s), at(s)); why != "" {
			t.Fatalf("restarted mid-drag: %s", why)
		}
	}
	if w.step(big, true, at(10), at(10)) == "" && w.step(big, true, at(11), at(11)) == "" {
		t.Fatal("never followed the new size")
	}

	// VALORANT loses a pixel when it isn't in front: the same buffer goes on.
	w = start()
	thin := game
	thin.H--
	for s := 1; s < 30; s++ {
		if why := w.step(thin, true, at(s), at(s)); why != "" {
			t.Fatalf("restarted for a pixel: %s", why)
		}
	}
	thin.H = game.H - 3
	if w.step(thin, true, at(30), at(30)) == "" && w.step(thin, true, at(31), at(31)) == "" && w.step(thin, true, at(32), at(32)) == "" {
		t.Fatal("missed a real change")
	}

	// Open but not drawing.
	w = start()
	if w.step(game, true, time.Time{}, at(100)) != "" || w.step(game, true, time.Time{}, at(121)) == "" {
		t.Fatal("a window that stopped drawing")
	}
}

// A window that stood still writes its pieces all at once: they still end two
// seconds apart.
func TestPieceEnds(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	var files []segFile
	for _, ms := range []int{2000, 4000, 14050, 14100, 14120, 14150, 14200, 16010, 18000, 18400} {
		files = append(files, segFile{mod: at(ms)})
	}
	want := []int{2000, 4000, 6010, 8010, 10010, 12010, 14010, 16010, 18000, 18400}
	for i, e := range pieceEnds(files) {
		if !e.Equal(at(want[i])) {
			t.Errorf("piece %d ends at %v, want %v", i, e.Sub(t0), at(want[i]).Sub(t0))
		}
	}
}

func TestAllDark(t *testing.T) {
	if !allDark([]byte{0, 3, 12}) || allDark([]byte{0, 0, 40}) {
		t.Fatal("black or not")
	}
}

// Nothing falls back to the whole screen by itself.
func TestScreenOnlyWhenSaid(t *testing.T) {
	m := New()
	m.game, m.gameName = "steam", "Contagion"
	if m.screenOKLocked() {
		t.Fatal("whole screen without a yes")
	}
	m.set.ScreenGames = []string{"contagion"}
	if !m.screenOKLocked() {
		t.Fatal("the yes isn't kept")
	}
	m.game, m.gameName = "league", ""
	if m.screenOKLocked() {
		t.Fatal("one game's yes counts for another")
	}
}
