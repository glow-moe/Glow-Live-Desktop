package fortnite

import (
	"crypto/aes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Fortnite's log never says who you eliminated, but the replay it records of
// each match (Saved\Demos) does, with the time, while the match runs. Only
// read: the file is opened for a moment per look, shared, so the game can
// write, rename or delete it meanwhile. Only the member's own eliminations
// leave this file; everyone else's are skipped.

// Elim is one of your own eliminations.
type Elim struct {
	At time.Time
}

const (
	replayMagic = 0x1CA2E27F
	chunkEvent  = 3
	// elimPlayers is where an elimination's two players start, after the
	// places they stood at.
	elimPlayers = 165
)

var errNotYet = errors.New("fortnite: replay not written this far yet")

// replay is how far one match's replay has been read.
type replay struct {
	path   string
	start  time.Time
	key    []byte
	offset int64
	bad    bool // not a file we can read: leave it alone
}

var following replay // Tick goroutine only

// NewElims is your eliminations written since the last call, in the match f
// is in or just left, oldest first.
func NewElims(f State, now time.Time) []Elim {
	joined := f.JoinedAt
	if !f.InMatch {
		// The last ones can land as you leave.
		if f.Last == nil || now.Sub(f.Last.EndedAt) > time.Minute {
			return nil
		}
		joined = f.Last.JoinedAt
	}
	id, err := hex.DecodeString(f.ID)
	if err != nil || len(id) != 16 || joined.IsZero() {
		return nil
	}
	path := newestReplay(filepath.Join(os.Getenv("LOCALAPPDATA"), "FortniteGame", "Saved", "Demos"))
	if path == "" {
		return nil
	}
	if path != following.path {
		following = replay{path: path}
	}
	out, _ := following.read(id)
	if following.start.Before(joined.Add(-2 * time.Minute)) {
		return nil // an older match's: this one has no replay (yet)
	}
	return out
}

// newestReplay is the replay being recorded: their names carry the time.
func newestReplay(dir string) string {
	files, _ := os.ReadDir(dir)
	newest := ""
	for _, f := range files {
		if n := f.Name(); strings.HasPrefix(n, "UnsavedReplay-") && strings.HasSuffix(n, ".replay") && n > newest {
			newest = n
		}
	}
	if newest == "" {
		return ""
	}
	return filepath.Join(dir, newest)
}

// read goes through what was added since the last look.
func (r *replay) read(id []byte) ([]Elim, error) {
	if r.bad {
		return nil, nil
	}
	fh, err := openShared(r.path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return nil, err
	}
	if r.offset == 0 {
		if err := r.header(fh, st.Size()); err != nil {
			r.bad = !errors.Is(err, errNotYet)
			return nil, err
		}
	}
	var out []Elim
	var h [8]byte
	for r.offset+8 <= st.Size() {
		if _, err := fh.ReadAt(h[:], r.offset); err != nil {
			return out, err
		}
		kind, size := binary.LittleEndian.Uint32(h[:]), int64(int32(binary.LittleEndian.Uint32(h[4:])))
		if kind > chunkEvent || size <= 0 || r.offset+8+size > st.Size() {
			break // still being written
		}
		if kind == chunkEvent && size < 4096 {
			b := make([]byte, size)
			if _, err := fh.ReadAt(b, r.offset+8); err != nil {
				return out, err
			}
			if at, ok := ownElim(b, r.key, id); ok {
				out = append(out, Elim{At: r.start.Add(at)})
			}
		}
		r.offset += 8 + size
	}
	return out, nil
}

// header reads when the match's recording began and the key its events are
// written with, both at the top of the file.
func (r *replay) header(f io.ReaderAt, size int64) error {
	b := make([]byte, min(size, 8192))
	if _, err := f.ReadAt(b, 0); err != nil && err != io.EOF {
		return err
	}
	c := cursor{b: b}
	if c.u32() != replayMagic {
		if c.short {
			return errNotYet
		}
		return errors.New("fortnite: not a replay")
	}
	if c.u32() >= 7 {
		c.skip(20 * int(int32(c.u32()))) // engine versions
	}
	c.skip(12) // length, network version, build
	c.str()    // the replay's name
	c.skip(4)
	ticks := c.u64()
	c.skip(4)
	encrypted := c.u32() == 1
	key := c.take(int(int32(c.u32())))
	if c.short {
		if size > 8192 {
			return errors.New("fortnite: replay header not understood")
		}
		return errNotYet
	}
	if ticks == 0 || encrypted && len(key) != 32 {
		return errNotYet
	}
	if encrypted {
		r.key = key
	}
	// 100 ns ticks since year 1, on this PC's clock.
	const epoch = 62135596800
	u := time.Unix(int64(ticks/1e7)-epoch, int64(ticks%1e7)*100).UTC()
	r.start = time.Date(u.Year(), u.Month(), u.Day(), u.Hour(), u.Minute(), u.Second(), u.Nanosecond(), time.Local)
	r.offset = int64(c.o)
	return nil
}

// ownElim is when (from the recording's start) an event says id eliminated
// someone else. A knock isn't one yet.
func ownElim(b, key, id []byte) (time.Duration, bool) {
	c := cursor{b: b}
	c.str()
	if c.str() != "playerElim" {
		return 0, false
	}
	c.str()
	at := time.Duration(c.u32()) * time.Millisecond
	c.skip(4)
	d := slices.Clone(c.take(int(int32(c.u32()))))
	if c.short {
		return 0, false
	}
	if key != nil {
		block, err := aes.NewCipher(key)
		if err != nil || len(d)%16 != 0 {
			return 0, false
		}
		for i := 0; i < len(d); i += 16 {
			block.Decrypt(d[i:i+16], d[i:i+16])
		}
	}
	p := cursor{b: d}
	p.skip(elimPlayers)
	out, by := p.player(), p.player()
	p.skip(1) // what with
	knocked := p.u32()
	if p.short || knocked != 0 || by != string(id) || out == by {
		return 0, false
	}
	return at, true
}

// cursor reads through b; short is set once it ran past the end.
type cursor struct {
	b     []byte
	o     int
	short bool
}

func (c *cursor) take(n int) []byte {
	if n < 0 || c.short || n > len(c.b)-c.o {
		c.short = true
		return nil
	}
	c.o += n
	return c.b[c.o-n : c.o]
}

func (c *cursor) skip(n int) { c.take(n) }

func (c *cursor) u32() uint32 {
	if b := c.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (c *cursor) u64() uint64 {
	if b := c.take(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}

// str is Unreal's string: its length, then the text and a zero (a negative
// length: two bytes a letter, never one we compare).
func (c *cursor) str() string {
	n := int(int32(c.u32()))
	if n < 0 {
		c.skip(-2 * n)
		return ""
	}
	return strings.TrimRight(string(c.take(n)), "\x00")
}

// player is who an elimination names: an account id, or "" for a bot.
func (c *cursor) player() string {
	kind := c.take(1)
	if kind == nil {
		return ""
	}
	switch kind[0] {
	case 0x03: // a bot
		return ""
	case 0x10: // a bot with a name
		c.str()
		return ""
	case 0x11:
		if n := c.take(1); n != nil {
			return string(c.take(int(n[0])))
		}
		return ""
	}
	c.short = true
	return ""
}
