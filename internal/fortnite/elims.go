package fortnite

import (
	"strings"
	"time"
)

// Fortnite's log never says who you eliminated, but the counter of your own
// eliminations writes a line each time it goes up in an unranked match ("Not
// ranked mode": it looks for the ranked counter first). It writes the same
// line once when the match's screen is put together, and once you're out it
// may count for whoever you watch, so neither of those counts.

const (
	elimLine    = "LogTemp: Error: Playlist Not ranked mode"
	elimBuildUp = "tag=Hud.Athena.Habanero.RankedKills" // right after it, at the same moment: the screen being built
)

// elimFeed takes the counter's lines; true when the line was one.
func (s *State) elimFeed(line string) bool {
	switch {
	case strings.Contains(line, elimLine):
		if s.InMatch && !s.Died && (s.Phase == "Aircraft" || s.Phase == "SafeZones" || s.Phase == "EndGame") {
			s.elims = append(s.elims, stamp(line).Local()) // the clip is named by it
		}
		return true
	case strings.Contains(line, elimBuildUp):
		if n := len(s.elims); n > 0 && s.elims[n-1].Equal(stamp(line)) {
			s.elims = s.elims[:n-1]
		}
		return true
	}
	return false
}

// TakeElims is when you eliminated someone since the last call, oldest first.
func TakeElims() []time.Time {
	mu.Lock()
	defer mu.Unlock()
	out := state.elims
	state.elims = nil
	return out
}
