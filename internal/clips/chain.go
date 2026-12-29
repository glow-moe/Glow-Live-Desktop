package clips

import (
	"strings"
	"time"
)

// Kills in a row: League counts the next one for 10 seconds, and the fifth for
// 30 after a quadra. A clip waits that long (and a little more, for the app's
// own look at the game) before it's written, so a slow penta is one clip with
// its name. The wait isn't in the clip: with no next kill it ends where it
// would have.
const (
	chainNext  = 13 * time.Second
	chainPenta = 33 * time.Second
)

// chainWait is how long a clip with this title waits for the next kill.
func chainWait(game, title string) time.Duration {
	if game != "league" || !chainPlay(title) || momentScore(title) >= 100 {
		return 0
	}
	if strings.HasPrefix(strings.ToUpper(title), "QUADRA") {
		return chainPenta
	}
	return chainNext
}

// chainPlay: one of a run of kills ("KILL as Ahri", "TRIPLE KILL as Ahri").
func chainPlay(title string) bool {
	n, rest, _ := strings.Cut(strings.ToUpper(strings.TrimSpace(title)), " ")
	switch n {
	case "KILL":
		return true
	case "DOUBLE", "TRIPLE", "QUADRA", "PENTA":
		return strings.HasPrefix(rest, "KILL")
	}
	return false
}

// apartLocked: p only waits for the next kill now, and this isn't it (a win, a
// steal), or it no longer fits in one clip. The new one gets its own.
func (m *Manager) apartLocked(p *pendingSave, title string, auto bool, now time.Time, after time.Duration) bool {
	if p.chain.IsZero() || !now.After(p.end) {
		return false
	}
	if auto && !chainPlay(title) {
		return true
	}
	fits := now.Add(after).Sub(p.first) <= maxClipSec*time.Second
	bigger := auto && p.auto && momentScore(title) > momentScore(p.title)
	return !fits && !(bigger && !smallKill(title))
}

// chainLocked keeps p open for the kill after this one. A penta is the last.
func (m *Manager) chainLocked(p *pendingSave, title string, now time.Time) {
	if !chainPlay(title) {
		return
	}
	d := chainWait(m.game, p.title)
	if d == 0 {
		p.chain = time.Time{}
	} else if c := now.Add(d); c.After(p.chain) {
		p.chain = c
	}
}
