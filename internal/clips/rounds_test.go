package clips

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestKeepRounds(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	lib := t.TempDir()
	m := New()
	m.set.Dir = lib
	src := roundsDir("123")
	if err := os.MkdirAll(filepath.Join(src, sideDir), 0o755); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 15, 21, 0, 0, 0, time.Local)
	m.rounds = map[string]map[int]string{"123": {}}
	for n := 1; n <= 3; n++ {
		id := "r" + string(rune('0'+n))
		_ = os.WriteFile(filepath.Join(src, id+".mp4"), []byte("video"), 0o644)
		b, _ := json.Marshal(clipMeta{Title: "Round", Game: "valorant", At: at.Add(time.Duration(n) * time.Minute).UnixMilli(), Seconds: 60, Auto: true, Clean: true})
		_ = os.WriteFile(metaFile(src, id), b, 0o644)
		m.rounds["123"][n] = id
	}
	told := 0
	m.OnSession(func(n int) { told = n })
	m.KeepRounds("123", map[int]string{2: "ACE on Ascent", 9: "4K on Ascent"})
	got := list(lib)
	if len(got) != 1 || got[0].Title != "ACE on Ascent" || got[0].ID != "VALORANT_2026-12-15_21-02-00_ACE_on_Ascent" {
		t.Fatalf("kept %+v", got)
	}
	if _, err := os.Stat(src); err == nil {
		t.Fatal("the round folder stayed")
	}
	if told != 1 {
		t.Fatalf("notice for %d", told)
	}
}
