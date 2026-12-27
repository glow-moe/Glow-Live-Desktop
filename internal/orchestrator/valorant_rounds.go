package orchestrator

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/glow-moe/glow-collector/internal/valorant"
)

// VALORANT doesn't say who killed whom while the match runs, only the score.
// So clips there go round by round (Sam 12-15): each time the score moves (a
// round ended) the clip buffer puts that round's last seconds aside, and once
// the match's details are in (each round's kills and clutches) the big rounds
// stay as clips ("ACE on Ascent", "4K", "CLUTCH 1v3", "3K") and the rest go.

// valRounds is the match being played, for its round clips.
type valRounds struct {
	session string // this match's key, while it runs (its start, unix ms)
	started int64  // when it began (unix ms): its details end after this
	score   int    // rounds played so far (both teams' scores)
	mapName string
	done    bool      // the details came and the rounds were sorted
	savedAt time.Time // the last round put aside
	ended   bool      // the match left INGAME (its last round put aside)
}

// OnRound is told each VALORANT round that ends (the match's key, the round's
// number); OnRounds, once the match's details are in, which to keep and as
// what (round number → title).
func (o *Orchestrator) OnRound(fn func(session string, n int)) {
	o.mu.Lock()
	o.onRound = fn
	o.mu.Unlock()
}

func (o *Orchestrator) OnRounds(fn func(session string, keep map[int]string)) {
	o.mu.Lock()
	o.onRounds = fn
	o.mu.Unlock()
}

// valorantRounds follows the score while in a match. Tick goroutine only.
func (o *Orchestrator) valorantRounds(v *valorant.State, mapName string, now time.Time) {
	r := &o.valR
	if v.Phase != "INGAME" {
		// The match is over. Its last round counts only if the score moved for
		// it before the end screen went; when it didn't, that round goes aside
		// now (the buffer still has it): the winning round, for a VICTORY.
		if r.session != "" && !r.done && !r.ended && r.score > 0 {
			r.ended = true
			if now.Sub(r.savedAt) > 20*time.Second {
				o.roundEnded(r.session, r.score+1)
			}
		}
		return
	}
	score := v.AllyScore + v.FoeScore
	if r.session == "" || r.done || score < r.score {
		// A new match (or the app saw this one start late).
		*r = valRounds{session: strconv.FormatInt(now.UnixMilli(), 10), started: now.UnixMilli(), score: score, mapName: mapName}
		return
	}
	if mapName != "" {
		r.mapName = mapName
	}
	if score == r.score {
		return
	}
	r.score = score
	r.savedAt = now
	o.roundEnded(r.session, score) // the round that just ended is number score
}

func (o *Orchestrator) roundEnded(session string, n int) {
	o.mu.Lock()
	fn := o.onRound
	o.mu.Unlock()
	if fn != nil {
		fn(session, n)
	}
}

// valorantKeep, once the details of the match being followed are in: the
// rounds worth keeping.
func (o *Orchestrator) valorantKeep(f *valorant.Final) {
	r := &o.valR
	if f == nil || r.session == "" || r.done || f.EndedAt < r.started {
		return
	}
	r.done = true
	keep := map[int]string{}
	last := 0
	for _, rd := range f.Rounds {
		if t := roundTitle(rd, r.mapName); t != "" {
			keep[rd.N] = t
		}
		last = max(last, rd.N)
	}
	// A win: the last round is the VICTORY clip, unless it's a bigger play
	// already (an ace that ended the match stays the ace).
	if last > 0 && won(f) && (keep[last] == "" || smallRound(keep[last])) {
		keep[last] = "VICTORY" + onMap(r.mapName)
	}
	o.mu.Lock()
	fn := o.onRounds
	o.mu.Unlock()
	if fn != nil {
		fn(r.session, keep)
	}
}

// roundTitle names a round worth a clip, "" for the rest: an ace, a 4K, a
// clutch against two or more, a 3K, and any other kill.
func roundTitle(rd valorant.FinalRound, mapName string) string {
	where := onMap(mapName)
	switch {
	case rd.Kills >= 5:
		return "ACE" + where
	case rd.Kills == 4:
		return "4K" + where
	case rd.Clutch >= 2:
		return fmt.Sprintf("CLUTCH 1v%d%s", rd.Clutch, where)
	case rd.Kills == 3:
		return "3K" + where
	case rd.Kills == 2:
		return "2K" + where
	case rd.Kills == 1:
		return "KILL" + where
	}
	return ""
}

// smallRound: a round kept only for a kill or two; a win is the better name.
func smallRound(title string) bool {
	return strings.HasPrefix(title, "KILL") || strings.HasPrefix(title, "2K")
}

func onMap(mapName string) string {
	if mapName == "" {
		return ""
	}
	return " on " + mapName
}

// won: the member's team took the match (deathmatch has no teams).
func won(f *valorant.Final) bool {
	mine := ""
	for _, p := range f.Players {
		if p.Self {
			mine = p.Team
		}
	}
	for _, t := range f.Teams {
		if t.Won && mine != "" && t.Team == mine {
			return true
		}
	}
	return false
}
