package orchestrator

import (
	"fmt"
	"strings"
	"time"

	"github.com/glow-moe/glow-collector/internal/cs2"
	"github.com/glow-moe/glow-collector/internal/discord"
	"github.com/glow-moe/glow-collector/internal/dota"
	"github.com/glow-moe/glow-collector/internal/fortnite"
	"github.com/glow-moe/glow-collector/internal/snapshot"
)

// A big play (an ace, a penta kill) takes over the Discord status line for
// flashFor, then the normal one comes back. glow.moe keeps the moment itself
// (its server/live-moments); this is only the status. Tick goroutine only.
const flashFor = 30 * time.Second

type momentFlash struct {
	text  string
	until time.Time
}

// flashMoment shows text for flashFor the first time key is seen (a key names
// one moment, so the frames after it don't start it again).
func (o *Orchestrator) flashMoment(key, text string, now time.Time) {
	if o.flashSeen == nil {
		o.flashSeen = map[string]time.Time{}
	}
	if _, seen := o.flashSeen[key]; seen {
		return
	}
	for k, at := range o.flashSeen {
		if now.Sub(at) > 12*time.Hour {
			delete(o.flashSeen, k)
		}
	}
	o.flashSeen[key] = now
	o.flash = momentFlash{text: text, until: now.Add(flashFor)}
	o.caught(text)
}

// caught hands a big play to the clip buffer (OnMoment), once per moment.
func (o *Orchestrator) caught(text string) {
	o.mu.Lock()
	fn := o.onMoment
	o.mu.Unlock()
	if fn != nil {
		fn(text)
	}
}

// fortniteWin: a Victory Royale is a clip, not a Discord flash (the card
// already says it). Once per match.
func (o *Orchestrator) fortniteWin(f fortnite.State, now time.Time) {
	if !f.Won || !f.InMatch || f.JoinedAt.IsZero() {
		return
	}
	if o.flashSeen == nil {
		o.flashSeen = map[string]time.Time{}
	}
	key := "fn:win:" + f.JoinedAt.Format(time.RFC3339Nano)
	if _, seen := o.flashSeen[key]; seen {
		return
	}
	o.flashSeen[key] = now
	o.caught("VICTORY ROYALE")
}

// dotaGodlike flashes Beyond Godlike: ten kills without dying, once a match
// (glow.moe's server/live-moments reads the same streak).
func (o *Orchestrator) dotaGodlike(s dota.Summary, now time.Time) {
	if s.Streak < 10 || s.Hero == "" {
		return
	}
	match := s.Match
	if match == "" {
		match = s.Hero
	}
	o.flashMoment("dota:"+match+":godlike", "BEYOND GODLIKE as "+dotaHeroName(s.Hero), now)
}

// withFlash puts a running flash on the status line.
func (o *Orchestrator) withFlash(a discord.Activity, now time.Time) discord.Activity {
	if o.flash.text != "" && now.Before(o.flash.until) {
		a.State = o.flash.text
	}
	return a
}

// cs2Ace flashes an ace: five kills in one round of Competitive or Premier.
func (o *Orchestrator) cs2Ace(s cs2.Summary, now time.Time) {
	if !s.Self || s.RoundKills < 5 || (s.Mode != "competitive" && s.Mode != "premier") {
		return
	}
	// Kills before this round stay the same through the round-end frames.
	o.flashMoment(fmt.Sprintf("cs2:%s:%d", s.Map, s.Kills-s.RoundKills), "ACE on "+cs2MapName(s.Map), now)
}

// leaguePenta flashes the member's own big plays from the match feed: a penta
// kill, a stolen Baron or Dragon, the team's ace when they finished it (the
// same lines glow.moe's server/live-moments reads).
func (o *Orchestrator) leaguePenta(s snapshot.Snapshot, now time.Time) {
	me := strings.TrimSpace(s.Me.RiotName)
	if me == "" {
		return
	}
	as := " as " + s.Me.ChampName
	for _, e := range s.Feed {
		if !strings.EqualFold(strings.TrimSpace(e.Who), me) {
			continue
		}
		key := "lol:" + s.Me.ChampKey + ":" + e.Time
		switch {
		case e.Text == "Penta Kill":
			o.flashMoment(key+":penta", "PENTA KILL"+as, now)
		case e.Text == "scored an Ace":
			o.flashMoment(key+":ace", "ACE"+as, now)
		case strings.HasPrefix(e.Text, "stole "):
			o.flashMoment(key+":steal", stealLine(e.Text)+as, now)
		}
	}
}

// stealLine is the big line for "stole Baron Nashor" / "stole a Cloud Drake".
func stealLine(text string) string {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "baron"):
		return "BARON STEAL"
	case strings.Contains(t, "elder"):
		return "ELDER STEAL"
	case strings.Contains(t, "herald"):
		return "HERALD STEAL"
	}
	return "DRAGON STEAL"
}
