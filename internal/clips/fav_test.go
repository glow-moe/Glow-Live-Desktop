package clips

import (
	"os"
	"testing"
	"time"
)

// Favorites stay when the folder is full and don't push new clips out, and
// one starred while it's being posted stays starred.
func TestFavoritesStay(t *testing.T) {
	dir := t.TempDir()
	m := New()
	m.SetSettings(Settings{Dir: dir})
	put := func(id, title string, at int64) {
		if err := os.WriteFile(mediaFile(dir, id, ""), make([]byte, 1000), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := writeMeta(dir, id, clipMeta{Title: title, Game: "league", At: at, Auto: true}); err != nil {
			t.Fatal(err)
		}
	}
	put("fav1", "KILL as Ahri", 1000) // the oldest and a single kill: first to go
	put("fav2", "KILL as Ahri", 1500)
	put("old", "PENTA KILL as Ahri", 2000)
	put("mid", "PENTA KILL as Ahri", 3000)
	put("new", "PENTA KILL as Ahri", 4000)
	if !m.SetFav("fav1", true) || !m.SetFav("fav2", true) || m.SetFav("nope", true) {
		t.Fatal("SetFav")
	}
	prune(dir, 2500)
	left := map[string]Clip{}
	for _, c := range list(dir) {
		left[c.ID] = c
	}
	if len(left) != 4 || !left["fav1"].Fav || !left["fav2"].Fav || left["mid"].ID == "" || left["new"].ID == "" {
		t.Fatalf("left %v", left)
	}

	meta, _ := readMeta(dir, "new") // a post starts here
	m.SetFav("new", true)
	meta.Posted = &Posted{ID: "g", Expires: time.Now().Add(time.Hour).UnixMilli()}
	_ = writeMeta(dir, "new", meta) // and ends here
	if now, _ := readMeta(dir, "new"); !now.Fav || now.Posted == nil {
		t.Fatalf("after posting: %+v", now)
	}
	m.SetFav("new", false)
	if now, _ := readMeta(dir, "new"); now.Fav || now.Posted == nil {
		t.Fatalf("star off: %+v", now)
	}
}
