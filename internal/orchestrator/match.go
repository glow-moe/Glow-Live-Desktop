package orchestrator

import (
	"strings"
	"time"

	"github.com/glow-moe/glow-collector/internal/clips"
	"github.com/glow-moe/glow-collector/internal/fortnite"
	"github.com/glow-moe/glow-collector/internal/live"
	"github.com/glow-moe/glow-collector/internal/snapshot"
)

// What the match on now is, for the clips' match folders (clips/matches.go).

func (o *Orchestrator) setMatch(m clips.MatchInfo) {
	o.mu.Lock()
	o.match = m
	o.mu.Unlock()
}

// Match is the match of the status just told (OnStatus).
func (o *Orchestrator) Match() clips.MatchInfo {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.match
}

func leagueMatch(data *live.AllGameData, s snapshot.Snapshot, now time.Time) clips.MatchInfo {
	if data == nil {
		return clips.MatchInfo{}
	}
	m := clips.MatchInfo{
		Start: now.Add(-time.Duration(data.GameData.GameTime * float64(time.Second))),
		Champ: s.Me.ChampName, Score: leagueVars(s)["kda"], Mode: s.MapName,
	}
	for _, e := range data.Events.Events {
		if e.EventName == "GameEnd" {
			switch strings.ToLower(e.Result) {
			case "win":
				m.Result = "win"
			case "lose":
				m.Result = "loss"
			}
		}
	}
	return m
}

// fortniteMatch: only what Fortnite says for sure. No kills where they can't
// be counted (ranked), and a place only alone.
func fortniteMatch(f fortnite.State) clips.MatchInfo {
	if f.InMatch {
		mode, _ := fortniteMode(f.Status)
		m := clips.MatchInfo{Key: f.JoinedAt.Format(time.RFC3339Nano), Start: f.JoinedAt, Mode: mode}
		if f.Won {
			m.Result, m.Place = "win", 1
		}
		if _, stw := stwPlace(f); f.Counted && !stw {
			m.Kills = &f.Kills
		}
		return m
	}
	l := f.Last
	if l == nil {
		return clips.MatchInfo{}
	}
	mode, _ := fortniteMode(l.Status)
	m := clips.MatchInfo{Key: l.JoinedAt.Format(time.RFC3339Nano), Start: l.JoinedAt, Mode: mode, Over: true}
	if l.Counted && !strings.HasPrefix(mode, "Save the World") {
		m.Kills = &l.Kills
	}
	switch {
	case l.Won:
		m.Result, m.Place = "win", 1
	case l.Died && l.Left > 2 && strings.Contains(mode, "Solo"):
		m.Place = l.Left
	}
	return m
}
