package gui

import (
	"fmt"
	"net/http"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
	"github.com/glow-moe/glow-collector/internal/pair"
	"github.com/glow-moe/glow-collector/internal/roblox"
)

// A Roblox badge is a clip. Roblox tells only glow.moe about them (the member
// signs in with Roblox there), so while a Roblox game is being recorded the
// app asks glow.moe which badges they just earned in it. They're there about a
// second after they're earned; the buffer still has the moment.

// badgeAnswer is glow.moe's GET /api/live/roblox-badges.
type badgeAnswer struct {
	On     bool `json:"on"`    // false: not signed in with Roblox, or no badges here
	Every  int  `json:"every"` // seconds until the next look
	Badges []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Ago  int64  `json:"ago"` // ms since it was earned
	} `json:"badges"`
}

type badgeMoment struct {
	title string
	at    time.Time
}

// badgeWatch decides when to ask and which badges are new.
type badgeWatch struct {
	place int64
	next  time.Time
	seen  map[string]bool
}

// due: time to ask about this place. Another game is asked about right away.
func (w *badgeWatch) due(place int64, now time.Time) bool {
	if place != w.place {
		w.place, w.next = place, time.Time{}
	}
	return !now.Before(w.next)
}

// take is the clips an answer asks for, the oldest first. since: when the
// recording started. A badge from before it (many games give one for coming
// in) has no picture, so no clip.
func (w *badgeWatch) take(a badgeAnswer, since, now time.Time) []badgeMoment {
	every := time.Duration(a.Every) * time.Second
	if every < 5*time.Second {
		every = 5 * time.Second
	}
	w.next = now.Add(every)
	if w.seen == nil {
		w.seen = map[string]bool{}
	}
	var out []badgeMoment
	for i := len(a.Badges) - 1; i >= 0; i-- {
		b := a.Badges[i]
		if b.ID == "" || w.seen[b.ID] {
			continue
		}
		w.seen[b.ID] = true
		at := now.Add(-time.Duration(b.Ago) * time.Millisecond)
		if at.Before(since) {
			applog.Printf("roblox: BADGE: %s came before the recording did", b.Name)
			continue
		}
		out = append(out, badgeMoment{"BADGE: " + b.Name, at})
	}
	return out
}

// followBadges runs for as long as the app does.
func (s *Server) followBadges() {
	var w badgeWatch
	for range time.Tick(time.Second) {
		st := s.clips.State()
		if st.Game != "roblox" || !st.Recording {
			continue
		}
		g, ok := roblox.Current()
		if !ok || !w.due(g.PlaceID, time.Now()) {
			continue
		}
		s.mu.Lock()
		base, tok := pair.BaseFrom(s.cfg.Endpoint), s.cfg.Token
		s.mu.Unlock()
		var a badgeAnswer
		status, err := siteCall(fmt.Sprintf("%s/api/live/roblox-badges?place=%d", base, g.PlaceID), tok, 15*time.Second, http.MethodGet, nil, &a)
		if err != nil || status != http.StatusOK {
			a = badgeAnswer{Every: 60}
		}
		for _, m := range w.take(a, s.clips.Since(), time.Now()) {
			applog.Printf("roblox: %s, %.1fs ago", m.title, time.Since(m.at).Seconds())
			s.clips.MomentAt(m.title, m.at)
		}
	}
}
