package gui

import (
	"fmt"
	"sync"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
	"github.com/glow-moe/glow-collector/internal/clips"
	"github.com/glow-moe/glow-collector/internal/ddragon"
	"github.com/glow-moe/glow-collector/internal/lcu"
)

// historyAsk is when League's match history is read for the clips' match
// folders: once when the client is first there, and after each game until the
// game is in it (the client takes a little while).
type historyAsk struct {
	mu     sync.Mutex
	inGame bool
	since  int64 // the last game's start (unix ms), waited for in the history
	left   int   // tries left
	next   time.Time
	busy   bool
	seen   bool
}

const historyEvery = 20 * time.Second

func (s *Server) leagueHistory(game string, inGame bool) {
	if game != "league" || !s.orch.ClipsAllowed() {
		return
	}
	h := &s.history
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if inGame {
		if !h.inGame {
			h.inGame, h.since = true, now.UnixMilli()
		}
		return
	}
	if !h.seen {
		h.seen, h.left = true, 3
	}
	if h.inGame {
		h.inGame, h.left, h.next = false, 15, now.Add(5*time.Second)
	}
	if h.left == 0 || h.busy || now.Before(h.next) {
		return
	}
	h.left--
	h.busy, h.next = true, now.Add(historyEvery)
	since := h.since
	s.mu.Lock()
	path := s.cfg.LeaguePath
	s.mu.Unlock()
	go func() {
		list, err := lcu.History(path)
		got := matchesFrom(list)
		if err == nil && len(got) > 0 {
			s.clips.AddHistory(got)
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		h.busy = false
		// In it: the newest one was going on when the game was first seen.
		if err == nil && (since == 0 || (len(got) > 0 && newest(got).End > since)) {
			h.left = 0
			applog.Printf("clips: %d matches from League's history", len(got))
		}
	}()
}

func newest(list []clips.Match) clips.Match {
	out := list[0]
	for _, x := range list {
		if x.Start > out.Start {
			out = x
		}
	}
	return out
}

func matchesFrom(list []lcu.HistoryGame) []clips.Match {
	var out []clips.Match
	for _, g := range list {
		m := clips.Match{
			ID: clips.HistoryID(g.ID), Game: "league", Start: g.CreatedAt, End: g.CreatedAt + int64(g.DurationSec)*1000,
			Champ: ddragon.ChampName(ddragon.ChampKeyByID(g.ChampID)), Mode: g.Queue, Seconds: g.DurationSec,
			Score: fmt.Sprintf("%d/%d/%d", g.Kills, g.Deaths, g.Assists), Result: "loss",
		}
		switch {
		case g.Remake:
			m.Result = "remake"
		case g.Win:
			m.Result = "win"
		}
		out = append(out, m)
	}
	return out
}
