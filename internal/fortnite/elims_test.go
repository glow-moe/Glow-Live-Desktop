package fortnite

import (
	"bytes"
	"crypto/aes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	testMe    = bytes.Repeat([]byte{0xAB}, 16)
	testOther = bytes.Repeat([]byte{0x22}, 16)
	testKey   = bytes.Repeat([]byte{7}, 32)
)

func le32(n uint32) []byte { return binary.LittleEndian.AppendUint32(nil, n) }
func ustr(s string) []byte { return append(le32(uint32(len(s)+1)), append([]byte(s), 0)...) }

func testHeader(start time.Time) []byte {
	b := append(le32(replayMagic), le32(7)...)
	b = append(b, le32(1)...)
	b = append(b, make([]byte, 20+12)...)
	b = append(b, ustr("Unsaved Replay")...)
	b = append(b, le32(0)...)
	wall := time.Date(start.Year(), start.Month(), start.Day(), start.Hour(), start.Minute(), start.Second(), 0, time.UTC)
	b = binary.LittleEndian.AppendUint64(b, uint64(wall.Unix()+62135596800)*1e7)
	b = append(b, le32(1)...)
	b = append(b, le32(1)...)
	return append(append(b, le32(32)...), testKey...)
}

func testPlayer(id []byte) []byte {
	if id == nil {
		return []byte{3}
	}
	return append([]byte{0x11, 16}, id...)
}

func testElim(out, by []byte, ms, knocked uint32) []byte {
	d := make([]byte, elimPlayers)
	d = append(append(d, testPlayer(out)...), testPlayer(by)...)
	d = append(append(d, 4), le32(knocked)...)
	d = append(d, 0, 0, 0, 0)
	d = append(d, make([]byte, 16-len(d)%16)...)
	c, _ := aes.NewCipher(testKey)
	for i := 0; i < len(d); i += 16 {
		c.Encrypt(d[i:], d[i:])
	}
	b := append(append(ustr("id"), ustr("playerElim")...), ustr("versionedEvent")...)
	b = append(append(append(b, le32(ms)...), le32(ms)...), le32(uint32(len(d)))...)
	return testChunk(3, append(b, d...))
}

func testChunk(kind uint32, b []byte) []byte {
	return append(append(le32(kind), le32(uint32(len(b)))...), b...)
}

func TestNewElims(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	following = replay{}
	dir := filepath.Join(base, "FortniteGame", "Saved", "Demos")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 27, 15, 0, 0, 0, time.Local)
	file := filepath.Join(dir, "UnsavedReplay-2026.12.27-15.00.00.replay")
	f := State{InMatch: true, ID: strings.Repeat("ab", 16), JoinedAt: start.Add(-20 * time.Second)}
	var whole []byte
	write := func(b []byte) {
		whole = append(whole, b...)
		if err := os.WriteFile(file, whole, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	look := func() []Elim { return NewElims(f, start) }

	head := testHeader(start)
	write(head[:40]) // the header half written
	if len(look()) != 0 {
		t.Fatal("read half a header")
	}
	write(head[40:])
	write(testChunk(1, make([]byte, 9000)))
	write(testElim(testOther, testMe, 60_000, 1)) // a knock
	write(testElim(testMe, testOther, 61_000, 0)) // out yourself
	write(testElim(testMe, testMe, 62_000, 0))    // by your own hand
	write(testElim(testOther, testOther, 63_000, 0))
	write(testElim(testOther, nil, 64_000, 0)) // a bot's
	if got := look(); len(got) != 0 {
		t.Fatalf("not yours: %v", got)
	}
	write(testElim(testOther, testMe, 65_000, 0))
	next := testElim(nil, testMe, 70_500, 0) // you, a bot
	write(next[:30])
	if got := look(); len(got) != 1 || !got[0].At.Equal(start.Add(65*time.Second)) {
		t.Fatalf("first %v", got)
	}
	write(next[30:])
	if got := look(); len(got) != 1 || !got[0].At.Equal(start.Add(70500*time.Millisecond)) {
		t.Fatalf("second %v", got)
	}
	if got := look(); len(got) != 0 {
		t.Fatalf("read twice: %v", got)
	}

	// The next match before its own replay is there: the old one isn't its.
	following = replay{}
	f.JoinedAt = start.Add(20 * time.Minute)
	if got := look(); len(got) != 0 {
		t.Fatalf("an older match's: %v", got)
	}
}

func TestReplayNotUnderstood(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x.replay")
	_ = os.WriteFile(file, bytes.Repeat([]byte{9}, 600), 0o644)
	r := replay{path: file}
	if out, err := r.read(testMe); err == nil || out != nil || !r.bad {
		t.Fatalf("%v %v %v", out, err, r.bad)
	}
}
