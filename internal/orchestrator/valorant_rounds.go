package orchestrator

import (
	"fmt"
	"strconv"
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
	done    bool // the details came and the rounds were sorted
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
	o.mu.Lock()
	fn := o.onRound
	o.mu.Unlock()
	if fn != nil {
		fn(r.session, score) // the round that just ended is number score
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
	for _, rd := range f.Rounds {
		if t := roundTitle(rd, r.mapName); t != "" {
			keep[rd.N] = t
		}
	}
	o.mu.Lock()
	fn := o.onRounds
	o.mu.Unlock()
	if fn != nil {
		fn(r.session, keep)
	}
}

// roundTitle names a round worth a clip, "" for the rest: an ace, a 4K, a
// clutch against two or more, a 3K.
func roundTitle(rd valorant.FinalRound, mapName string) string {
	where := ""
	if mapName != "" {
		where = " on " + mapName
	}
	switch {
	case rd.Kills >= 5:
		return "ACE" + where
	case rd.Kills == 4:
		return "4K" + where
	case rd.Clutch >= 2:
		return fmt.Sprintf("CLUTCH 1v%d%s", rd.Clutch, where)
	case rd.Kills == 3:
		return "3K" + where
	}
	return ""
}
