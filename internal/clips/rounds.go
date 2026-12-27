package clips

import (
	"os"
	"path/filepath"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
)

// VALORANT round clips (orchestrator/valorant_rounds.go): each round's last
// roundSec go aside in a folder of their own in %TEMP% while the match runs
// (the buffer's pieces joined, nothing encoded again); when the match's
// details say which rounds were big, those move into the clips as clips the
// app caught, and the folder goes. A folder whose details never came (the
// game closed first) goes after roundsKeep.
const (
	roundSec   = 60 // under glow.moe's 65 seconds a clip
	roundsKeep = 3 * time.Hour
)

func roundsDir(session string) string {
	return filepath.Join(os.TempDir(), "glow-rounds", session)
}

// RoundEnd puts the round that just ended aside (round n of the match
// session).
func (m *Manager) RoundEnd(session string, n int) {
	m.mu.Lock()
	rec := m.rec
	if rec == nil || !rec.alive() || !m.set.On || !validID(session) {
		m.mu.Unlock()
		return
	}
	now := time.Now()
	p := pendingSave{title: "Round", game: m.clipGameLocked(), source: m.game, auto: true, at: now, end: now, first: now.Add(-roundSec * time.Second)}
	p.clean = cleanSpan(m.focus, p.first, p.end, p.at)
	if m.rounds == nil {
		m.rounds = map[string]map[int]string{}
	}
	if m.rounds[session] == nil {
		m.rounds[session] = map[int]string{}
		go dropOldRounds(session)
	}
	m.mu.Unlock()
	go func() {
		dir := roundsDir(session)
		c, err := writeClip(rec.ringDir(), dir, p)
		if err != nil {
			applog.Printf("clips: round %d not kept aside: %v", n, err)
			return
		}
		m.mu.Lock()
		if m.rounds[session] != nil {
			m.rounds[session][n] = c.ID
		}
		m.mu.Unlock()
	}()
}

// KeepRounds: the match's details are in. The rounds in keep (number →
// title) become clips; the rest go with the folder.
func (m *Manager) KeepRounds(session string, keep map[int]string) {
	if !validID(session) {
		return
	}
	// The last round's save may still be writing: give it a moment.
	time.Sleep(3 * time.Second)
	m.mu.Lock()
	ids := m.rounds[session]
	delete(m.rounds, session)
	lib := m.libraryDirLocked()
	autoPost, kills := m.set.AutoPost, m.set.Kills
	maxBytes := int64(m.set.MaxGB) << 30
	cb, told := m.onSaved, m.onSession
	m.mu.Unlock()
	src := roundsDir(session)
	defer os.RemoveAll(src)
	var kept []Clip
	big := 0
	for n, title := range keep {
		if smallKill(title) && !kills {
			continue
		}
		id, ok := ids[n]
		if !ok {
			continue
		}
		meta, ok := readMeta(src, id)
		if !ok {
			continue
		}
		meta.Title, meta.Auto = title, true
		meta.Offset = meta.Seconds / 2 // the round's picture: its middle, not the end screen
		p := pendingSave{title: title, game: meta.Game, source: "valorant", at: time.UnixMilli(meta.At)}
		if err := os.MkdirAll(lib, 0o755); err != nil || ensureSideDir(lib) != nil {
			return
		}
		newID := clipID(p, lib)
		if os.Rename(mediaFile(src, id, ""), mediaFile(lib, newID, "")) != nil {
			if copyFile(mediaFile(src, id, ""), mediaFile(lib, newID, "")) != nil {
				continue
			}
		}
		_ = copyFile(thumbFile(src, id, ""), thumbFile(lib, newID, ""))
		if writeMeta(lib, newID, meta) != nil {
			continue
		}
		c := Clip{ID: newID, Title: title, Game: meta.Game, At: meta.At, Seconds: meta.Seconds, Auto: true, Kill: smallKill(title)}
		kept = append(kept, c)
		if !smallKill(title) {
			big++
		}
		applog.Printf("clips: kept round %d as %q", n, title)
		m.mu.Lock()
		if autoPost && meta.Clean && momentScore(title) >= autoMin {
			m.autoQueue = append(m.autoQueue, newID)
		}
		m.mu.Unlock()
	}
	if len(kept) == 0 {
		return
	}
	prune(lib, maxBytes)
	m.mu.Lock()
	if !m.live {
		m.autoSoonLocked()
	}
	m.mu.Unlock()
	for _, c := range kept {
		if cb != nil {
			cb(c)
		}
	}
	// The game's end notice came before the details: this one says what the
	// rounds gave.
	if told != nil && big > 0 {
		told(big)
	}
}

// dropOldRounds removes round folders whose match never got its details.
func dropOldRounds(keep string) {
	base := filepath.Join(os.TempDir(), "glow-rounds")
	ents, _ := os.ReadDir(base)
	for _, e := range ents {
		if !e.IsDir() || e.Name() == keep {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > roundsKeep {
			_ = os.RemoveAll(filepath.Join(base, e.Name()))
		}
	}
}
