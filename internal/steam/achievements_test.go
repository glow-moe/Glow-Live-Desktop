package steam

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// kvb builds binary KeyValues for the tests.
type kvb struct{ bytes.Buffer }

func (b *kvb) open(k string) { b.WriteByte(0); b.WriteString(k); b.WriteByte(0) }
func (b *kvb) close()        { b.WriteByte(8) }
func (b *kvb) str(k, v string) {
	b.WriteByte(1)
	b.WriteString(k)
	b.WriteByte(0)
	b.WriteString(v)
	b.WriteByte(0)
}
func (b *kvb) num(k string, v int32) {
	b.WriteByte(2)
	b.WriteString(k)
	b.WriteByte(0)
	_ = binary.Write(&b.Buffer, binary.LittleEndian, v)
}

func statsBytes(times map[string]int32) []byte {
	var b kvb
	b.open("cache")
	b.num("crc", 1)
	b.open("4")
	b.num("data", 19)
	b.close()
	b.open("21")
	b.num("data", 3)
	b.open("AchievementTimes")
	for k, v := range times {
		b.num(k, v)
	}
	b.close()
	b.close()
	b.close()
	b.close()
	return b.Bytes()
}

func schemaBytes() []byte {
	var b kvb
	b.open("238430")
	b.open("stats")
	b.open("21")
	b.open("bits")
	b.open("0")
	b.str("name", "ACH_STAY_OUT")
	b.open("display")
	b.open("name")
	b.str("english", "And Stay Out!")
	b.str("turkish", "Ve Dışarıda Kal!")
	b.close()
	b.close()
	b.close()
	b.open("1")
	b.open("display")
	b.str("name", "Handyman")
	b.close()
	b.close()
	b.close()
	b.close()
	b.close()
	b.close()
	b.close()
	return b.Bytes()
}

func TestUnlocksAndNames(t *testing.T) {
	got := unlocks(statsBytes(map[string]int32{"0": 1605512752}))
	if got["21/0"] != 1605512752 || len(got) != 1 {
		t.Fatalf("unlocks = %v", got)
	}
	s := schemaBytes()
	if n := achievementName(s, 238430, "21/0"); n != "And Stay Out!" {
		t.Fatalf("name = %q", n)
	}
	if n := achievementName(s, 238430, "21/1"); n != "Handyman" {
		t.Fatalf("plain name = %q", n)
	}
	if n := achievementName(s, 238430, "21/9"); n != "" {
		t.Fatalf("missing = %q", n)
	}
	if unlocks([]byte{0, 'x'}) != nil || parseKV(nil) != nil {
		t.Fatal("broken files should read as nothing")
	}
}

func TestAchievementWatch(t *testing.T) {
	dir := t.TempDir()
	stats := filepath.Join(dir, "UserGameStats_119444_238430.bin")
	_ = os.WriteFile(filepath.Join(dir, "UserGameStatsSchema_238430.bin"), schemaBytes(), 0o644)
	now := time.Now()
	write := func(times map[string]int32, mod time.Time) {
		if err := os.WriteFile(stats, statsBytes(times), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(stats, mod, mod)
	}
	w := &AchievementWatch{dir: dir}
	write(map[string]int32{"1": 1605512752}, now.Add(-time.Hour))
	if got := w.Check(238430, now); got != nil {
		t.Fatalf("first look learns only: %v", got)
	}
	// Steam writes the file again with a new unlock.
	now = now.Add(5 * time.Second)
	write(map[string]int32{"1": 1605512752, "0": int32(now.Unix())}, now)
	if got := w.Check(238430, now); len(got) != 1 || got[0] != "And Stay Out!" {
		t.Fatalf("new unlock = %v", got)
	}
	// Same file: nothing new.
	now = now.Add(5 * time.Second)
	if got := w.Check(238430, now); got != nil {
		t.Fatalf("again = %v", got)
	}
	// An old unlock arriving late (a sync from another PC) is no clip.
	now = now.Add(5 * time.Second)
	write(map[string]int32{"1": 1605512752, "0": int32(now.Unix()), "5": 1605512752}, now)
	if got := w.Check(238430, now); got != nil {
		t.Fatalf("old unlock = %v", got)
	}
	// The game closed: the next one starts over.
	if got := w.Check(0, now); got != nil {
		t.Fatal(got)
	}
}

// The real cache on this PC, when there is one (Contagion).
func TestRealStatsCache(t *testing.T) {
	dir := statsDir()
	if dir == "" {
		t.Skip("no Steam here")
	}
	file, _ := statsFile(dir, 238430)
	if file == "" {
		t.Skip("no Contagion stats")
	}
	b, _ := os.ReadFile(file)
	got := unlocks(b)
	schema, _ := os.ReadFile(filepath.Join(dir, "UserGameStatsSchema_238430.bin"))
	n := 0
	for k := range got {
		if achievementName(schema, 238430, k) != "" {
			n++
		}
	}
	t.Logf("%d unlocks, %d named", len(got), n)
	if len(got) == 0 || n == 0 {
		t.Fatal("couldn't read the real cache")
	}
}
