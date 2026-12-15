package clips

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func segs(base time.Time, ends ...float64) []segFile {
	var out []segFile
	for i, e := range ends {
		out = append(out, segFile{path: string(rune('a' + i)), mod: base.Add(time.Duration(e * float64(time.Second))), size: 1})
	}
	return out
}

func TestPickSegments(t *testing.T) {
	base := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	at := func(s float64) time.Time { return base.Add(time.Duration(s * float64(time.Second))) }
	files := segs(base, 2, 4, 6, 8, 10, 12, 14)

	// The span 5..9 sits in the pieces ending at 6, 8, 10; 14 is still open.
	got, start, ready := pickSegments(files, at(5), at(9))
	if !ready || len(got) != 3 || got[0].path != "c" || got[2].path != "e" {
		t.Fatalf("picked %v ready %v", got, ready)
	}
	if !start.Equal(at(4)) {
		t.Fatalf("start %v, want 4s", start)
	}

	// The end falls in the newest piece, which is still being written.
	if _, _, ready := pickSegments(files, at(8), at(13)); ready {
		t.Fatal("ready while the last piece is open")
	}

	// A span older than the buffer has nothing.
	if got, _, ready := pickSegments(files, at(-30), at(-20)); ready || len(got) != 0 {
		t.Fatalf("old span picked %v", got)
	}

	// Files come in by time, not name: a wrapped ring still sorts right.
	if _, _, ready := pickSegments(nil, at(0), at(1)); ready {
		t.Fatal("ready with no pieces")
	}
}

func TestSaveMergesMoments(t *testing.T) {
	m := New()
	m.set = Settings{On: true, Before: 20, After: 8}
	m.rec = fakeRec{}
	m.mu.Lock()
	now := time.Now()
	m.pending = &pendingSave{title: "", auto: false, at: now, end: now.Add(2 * time.Second), first: now.Add(-20 * time.Second)}
	m.mu.Unlock()
	if !m.save("PENTA KILL as Akali", true) {
		t.Fatal("second moment refused")
	}
	p := m.pending
	if p.title != "PENTA KILL as Akali" || !p.auto {
		t.Fatalf("title %q auto %v: a caught moment names the clip", p.title, p.auto)
	}
	if p.end.Sub(now) < 7*time.Second {
		t.Fatalf("end not pushed out: %v", p.end.Sub(now))
	}
	// Never past a minute from the start.
	p.first = now.Add(-55 * time.Second)
	end := p.end
	m.save("ACE", true)
	if !p.end.Equal(end) {
		t.Fatal("clip grew past a minute")
	}
}

type fakeRec struct{}

func (fakeRec) pid() int { return 0 }

func (fakeRec) ringDir() string { return "" }
func (fakeRec) encoder() string { return "test" }
func (fakeRec) audio() bool     { return false }
func (fakeRec) alive() bool     { return true }
func (fakeRec) errText() string { return "" }
func (fakeRec) stop()           {}

func TestClipNames(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 14, 18, 30, 5, 0, time.Local)
	id := clipID(pendingSave{title: `ACE on Mirage: "clutch"?`, at: at}, dir)
	if id != "2026-12-14 18-30-05 ACE on Mirage clutch" {
		t.Fatalf("id %q", id)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if again := clipID(pendingSave{title: `ACE on Mirage: "clutch"?`, at: at}, dir); again != id+" (2)" {
		t.Fatalf("second id %q", again)
	}
	if k := clipID(pendingSave{game: "league", at: at}, dir); k != "2026-12-14 18-30-05 League" {
		t.Fatalf("clip key id %q", k)
	}
	for _, bad := range []string{"", "../x", `a\b`, "a/b", "c:x"} {
		if validID(bad) {
			t.Fatalf("%q passed", bad)
		}
	}
}

func TestPruneOnlyOwnClips(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("mine.mp4")
	write("mine.json")
	write("theirs.mp4") // no sidecar: not ours
	if got := list(dir); len(got) != 1 || got[0].ID != "mine" {
		t.Fatalf("list %v", got)
	}
	m := &Manager{set: Settings{Dir: dir}}
	if m.Delete("theirs") {
		t.Fatal("deleted a video the app didn't make")
	}
	if !m.Delete("mine") {
		t.Fatal("couldn't delete own clip")
	}
	if _, err := os.Stat(filepath.Join(dir, "theirs.mp4")); err != nil {
		t.Fatal("other video gone")
	}
}

func TestRecordable(t *testing.T) {
	for _, g := range []string{"league", "cs2", "steam", "pc", "fortnite"} {
		if !Recordable(g) {
			t.Fatalf("%s not recorded", g)
		}
	}
	for _, g := range []string{"", "anime", "manga", "music"} {
		if Recordable(g) {
			t.Fatalf("%q recorded", g)
		}
	}
}

func TestPruneUnpostedFirst(t *testing.T) {
	dir := t.TempDir()
	clip := func(id string, at int64, posted bool, size int) {
		meta := clipMeta{Title: id, At: at, Seconds: 10}
		if posted {
			meta.Posted = &Posted{ID: "g" + id, Expires: time.Now().Add(time.Hour).UnixMilli()}
		}
		_ = writeMeta(dir, id, meta)
		_ = os.WriteFile(filepath.Join(dir, id+".mp4"), make([]byte, size), 0o644)
	}
	clip("old-posted", 1, true, 400)
	clip("old", 2, false, 400)
	clip("mid", 3, false, 400)
	clip("new", 4, false, 400)
	prune(dir, 900) // room for two
	var left []string
	for _, c := range list(dir) {
		left = append(left, c.ID)
	}
	if len(left) != 2 || left[0] != "new" || left[1] != "old-posted" {
		t.Fatalf("left %v, want [new old-posted]", left)
	}
}
