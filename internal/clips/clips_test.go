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
	if !m.save("PENTA KILL as Akali", true, time.Now()) {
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
	m.save("ACE", true, time.Now())
	if !p.end.Equal(end) {
		t.Fatal("clip grew past a minute")
	}
}

type fakeRec struct{}

func (fakeRec) pid() int { return 0 }

func (fakeRec) ringDir() string { return "" }
func (fakeRec) encoder() string { return "test" }
func (fakeRec) audio() bool     { return false }
func (fakeRec) mic() bool       { return false }
func (fakeRec) alive() bool     { return true }
func (fakeRec) errText() string { return "" }
func (fakeRec) detail() string  { return "" }
func (fakeRec) stop()           {}

func TestClipNames(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 14, 18, 30, 5, 0, time.Local)
	id := clipID(pendingSave{title: `ACE on Mirage: "clutch"?`, at: at}, dir)
	if id != "2026-12-14_18-30-05_ACE_on_Mirage_clutch" {
		t.Fatalf("id %q", id)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if again := clipID(pendingSave{title: `ACE on Mirage: "clutch"?`, at: at}, dir); again != id+"_2" {
		t.Fatalf("second id %q", again)
	}
	if k := clipID(pendingSave{game: "league", at: at}, dir); k != "League_2026-12-14_18-30-05" {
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

func TestClipGameName(t *testing.T) {
	m := New()
	m.Follow(true, "steam", "Contagion", true)
	m.mu.Lock()
	got := m.clipGameLocked()
	m.mu.Unlock()
	if got != "Contagion" {
		t.Fatalf("steam game saved as %q", got)
	}
	m.Follow(true, "league", "League of Legends", true)
	m.mu.Lock()
	got = m.clipGameLocked()
	m.mu.Unlock()
	if got != "league" {
		t.Fatalf("a game the app reads keeps its key, got %q", got)
	}
	if id := clipID(pendingSave{game: "Contagion"}, t.TempDir()); id != "Contagion_0001-01-01_00-00-00" {
		t.Fatalf("file name %q", id)
	}
	if GameName("Contagion") != "Contagion" || GameName("steam") != "Steam" {
		t.Fatal("names")
	}
}

func TestRecordingNote(t *testing.T) {
	if a, b := recordingNote("league", "league", "F8"); a != "Auto clips are on" || b != "Big plays in League of Legends save themselves" {
		t.Fatalf("%q %q", a, b)
	}
	if a, b := recordingNote("steam", "Contagion", "F8"); a != "Recording" || b != "F8 saves a clip · Contagion" {
		t.Fatalf("%q %q", a, b)
	}
}

func TestFileNames(t *testing.T) {
	at := time.Date(2026, 12, 15, 16, 17, 10, 0, time.Local)
	dir := t.TempDir()
	for _, c := range []struct {
		p    pendingSave
		want string
	}{
		{pendingSave{game: "Contagion", source: "steam", at: at}, "Contagion_Steam_2026-12-15_16-17-10"},
		{pendingSave{title: "PENTA KILL as Ahri", game: "league", source: "league", at: at}, "League_2026-12-15_16-17-10_PENTA_KILL_as_Ahri"},
		{pendingSave{title: "Screenshot", game: "Baldur's Gate 3", source: "steam", at: at}, "Baldurs_Gate_3_Steam_2026-12-15_16-17-10_Screenshot"},
		{pendingSave{game: "steam", source: "steam", at: at}, "2026-12-15_16-17-10"},
	} {
		if got := clipID(c.p, dir); got != c.want {
			t.Errorf("got %q want %q", got, c.want)
		}
	}
}

func TestSidecarsMoveToHiddenFolder(t *testing.T) {
	dir := t.TempDir()
	// An earlier build's clip: everything in the folder itself.
	_ = os.WriteFile(filepath.Join(dir, "old.mp4"), []byte("video"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "old.jpg"), []byte("thumb"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "old.json"), []byte(`{"title":"Clip","game":"cs2","at":1}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "shot.jpg"), []byte("picture"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "shot.json"), []byte(`{"kind":"shot","title":"Screenshot","game":"x","at":2}`), 0o644)
	got := list(dir)
	if len(got) != 2 {
		t.Fatalf("list %+v", got)
	}
	for _, p := range []string{"old.mp4", "shot.jpg", ".glow/old.json", ".glow/old.jpg", ".glow/shot.json"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range []string{"old.json", "old.jpg", "shot.json"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err == nil {
			t.Errorf("%s still in the folder", p)
		}
	}
	m := New()
	m.set.Dir = dir
	if p, ok := m.Path("old", "jpg"); !ok || filepath.Base(filepath.Dir(p)) != ".glow" {
		t.Fatalf("thumb %q %v", p, ok)
	}
	if p, ok := m.Path("shot", "jpg"); !ok || filepath.Dir(p) != dir {
		t.Fatalf("shot %q %v", p, ok)
	}
	if _, ok := m.Path("shot", "mp4"); ok {
		t.Fatal("a screenshot has no video")
	}
	if !m.Delete("old") {
		t.Fatal("delete")
	}
	if _, err := os.Stat(filepath.Join(dir, ".glow", "old.json")); err == nil {
		t.Fatal("sidecar stayed")
	}
}

func TestOffGames(t *testing.T) {
	m := New()
	m.set.OffGames = []string{"contagion", "league"}
	m.mu.Lock()
	m.game, m.gameName = "steam", "Contagion"
	off := m.offLocked()
	m.game = "valorant"
	val := m.offLocked()
	m.game = "league"
	lol := m.offLocked()
	m.mu.Unlock()
	if !off || val || !lol {
		t.Fatalf("contagion %v valorant %v league %v", off, val, lol)
	}
	m.Follow(true, "steam", "Contagion", true)
	if st := m.State(); m.live || !st.Off || st.ClipGame != "Contagion" {
		t.Fatalf("live %v state %+v", m.live, st)
	}
	m.Follow(true, "valorant", "", true)
	if st := m.State(); !m.live || st.Off {
		t.Fatalf("valorant should record: live %v", m.live)
	}
}

func TestDiskLow(t *testing.T) {
	m := New()
	m.set.Dir = t.TempDir()
	m.mu.Lock()
	low := m.diskLowLocked()
	m.diskLow, m.diskAt = true, time.Now() // as if the drive were full
	again := m.diskLowLocked()
	m.mu.Unlock()
	if low || !again {
		t.Fatalf("low %v again %v", low, again)
	}
}
