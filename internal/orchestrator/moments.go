package orchestrator

import (
	"fmt"
	"strings"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
	"github.com/glow-moe/glow-collector/internal/cs2"
	"github.com/glow-moe/glow-collector/internal/discord"
	"github.com/glow-moe/glow-collector/internal/dota"
	"github.com/glow-moe/glow-collector/internal/fortnite"
	"github.com/glow-moe/glow-collector/internal/live"
	"github.com/glow-moe/glow-collector/internal/snapshot"
	"github.com/glow-moe/glow-collector/internal/steam"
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

// catchOnce is a smaller play (a double, a triple): a clip, no Discord flash,
// once per key.
func (o *Orchestrator) catchOnce(key, text string, now time.Time) {
	if o.flashSeen == nil {
		o.flashSeen = map[string]time.Time{}
	}
	if _, seen := o.flashSeen[key]; seen {
		return
	}
	o.flashSeen[key] = now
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

// fortniteChain is the eliminations in a row so far.
type fortniteChain struct {
	n    int
	last time.Time
}

const (
	fortniteGap = 10 * time.Second // the next one within this makes it a double, a triple
	// fortniteOld: an elimination read later than this has left the clip
	// buffer (or was before the app opened).
	fortniteOld = 45 * time.Second
)

// fortniteKills: each elimination of the member's own (from the match's
// replay, some seconds late) is a clip; several in a row name it.
func (o *Orchestrator) fortniteKills(elims []fortnite.Elim, now time.Time) {
	if len(elims) == 0 {
		return
	}
	o.mu.Lock()
	fn := o.onMomentAt
	o.mu.Unlock()
	c := &o.fnRun
	for _, e := range elims {
		if c.n > 0 && e.At.Sub(c.last) <= fortniteGap {
			c.n++
		} else {
			c.n = 1
		}
		c.last = e.At
		late := now.Sub(e.At)
		applog.Printf("fortnite: elimination %d in a row, read %.1fs after", c.n, late.Seconds())
		if fn == nil || late > fortniteOld || late < -5*time.Second {
			continue
		}
		fn([]string{"KILL", "DOUBLE KILL", "TRIPLE KILL", "QUADRA KILL", "PENTA KILL"}[min(c.n, 5)-1], e.At)
	}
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

// dotaMultiGap: Dota counts a multi-kill while each kill comes within this
// many seconds of the last.
const dotaMultiGap = 18

// dotaChain is the member's kills in a row in one match (game clock).
type dotaChain struct {
	match       string
	kills       int // kills seen so far
	run         int // kills in the current run
	runStart    int // kills when the run began (names the moment)
	lastAt      int // game clock of the run's last kill
	initialized bool
}

// dotaName is Dota's own name for a run of kills.
func dotaName(run int) string {
	switch {
	case run >= 5:
		return "RAMPAGE"
	case run == 4:
		return "ULTRA KILL"
	case run == 3:
		return "TRIPLE KILL"
	case run == 2:
		return "DOUBLE KILL"
	case run == 1:
		return "KILL"
	}
	return ""
}

// dotaMulti: a double kill up to a rampage, from the kill count and the game
// clock in Dota's game state (it doesn't say multi-kills itself). Ultra kill
// and rampage flash on Discord; a kill, a double or a triple is a clip alone.
func (o *Orchestrator) dotaMulti(s dota.Summary, now time.Time) {
	if s.Hero == "" {
		return
	}
	match := s.Match
	if match == "" {
		match = s.Hero
	}
	c := &o.dotaRun
	if !c.initialized || c.match != match || s.Kills < c.kills {
		// A new match (or the app started mid-match): count from here.
		*c = dotaChain{match: match, kills: s.Kills, initialized: true}
		return
	}
	for c.kills < s.Kills {
		c.kills++
		if c.run > 0 && s.Clock-c.lastAt <= dotaMultiGap {
			c.run++
		} else {
			c.run, c.runStart = 1, c.kills
		}
		c.lastAt = s.Clock
	}
	name := dotaName(c.run)
	if name == "" {
		return
	}
	key := fmt.Sprintf("dota:%s:%d:%d", match, c.runStart, min(c.run, 5))
	line := name + " as " + dotaHeroName(s.Hero)
	if c.run >= 4 {
		o.flashMoment(key, line, now)
	} else {
		o.catchOnce(key, line, now)
	}
}

// withFlash puts a running flash on the status line.
func (o *Orchestrator) withFlash(a discord.Activity, now time.Time) discord.Activity {
	if o.flash.text != "" && now.Before(o.flash.until) {
		a.State = o.flash.text
	}
	return a
}

// cs2Ace: a 3K, a 4K or an ace (five) in one round of Competitive or
// Premier. Each count is a clip once; the ace and the 4K flash on Discord.
// A round that goes 3K, 4K, ace while the clip still records stays one clip
// named after the biggest.
func (o *Orchestrator) cs2Ace(s cs2.Summary, now time.Time) {
	if !s.Self || s.RoundKills < 3 || (s.Mode != "competitive" && s.Mode != "premier") {
		return
	}
	// Kills before this round stay the same through the round-end frames.
	key := fmt.Sprintf("cs2:%s:%d", s.Map, s.Kills-s.RoundKills)
	where := " on " + cs2MapName(s.Map)
	switch {
	case s.RoundKills >= 5:
		o.flashMoment(key, "ACE"+where, now)
	case s.RoundKills == 4:
		o.flashMoment(key+":4k", "4K"+where, now)
	default:
		o.catchOnce(key+":3k", "3K"+where, now)
	}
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
		case e.Text == "Quadra Kill":
			o.flashMoment(key+":quadra", "QUADRA KILL"+as, now)
		case e.Text == "Triple Kill":
			o.catchOnce(key+":triple", "TRIPLE KILL"+as, now)
		case e.Text == "Double Kill":
			o.catchOnce(key+":double", "DOUBLE KILL"+as, now)
		case e.Text == "scored an Ace":
			// ARAM (the Howling Abyss, Mayhem too) sends its Ace near every
			// kill (seen 12-15): no clip and no flash there.
			if s.MapName != "Howling Abyss" {
				o.flashMoment(key+":ace", "ACE"+as, now)
			}
		case strings.HasPrefix(e.Text, "stole "):
			o.flashMoment(key+":steal", stealLine(e.Text)+as, now)
		}
	}
}

// leagueKills: each kill of the member's own, for the clips (every kill is
// one; those close together stay one clip, named after the biggest). From the
// game's own events: only fresh ones, so an app opened mid-match doesn't clip
// what happened before.
func (o *Orchestrator) leagueKills(data *live.AllGameData, s snapshot.Snapshot, now time.Time) {
	me := strings.TrimSpace(s.Me.RiotName)
	if data == nil || me == "" {
		return
	}
	for _, e := range data.Events.Events {
		if e.EventName != "ChampionKill" || !strings.EqualFold(strings.TrimSpace(e.KillerName), me) || data.GameData.GameTime-e.EventTime > killFresh {
			continue
		}
		o.catchOnce(fmt.Sprintf("lol:kill:%s:%d:%.2f", s.Me.ChampKey, e.EventID, e.EventTime), "KILL as "+s.Me.ChampName, now)
	}
}

// killFresh: a kill older than this (game seconds) was before the app looked.
const killFresh = 15

// cs2Kills: a round's first kills (cs2Ace has the 3K and up), in the modes
// played in rounds.
func (o *Orchestrator) cs2Kills(s cs2.Summary, now time.Time) {
	if !s.Self || s.RoundKills < 1 {
		return
	}
	name := "KILL"
	switch s.Mode {
	case "competitive", "premier":
		if s.RoundKills > 2 {
			return
		}
		if s.RoundKills == 2 {
			name = "2K"
		}
	case "wingman", "casual":
	default:
		return
	}
	o.catchOnce(fmt.Sprintf("cs2:%s:%d:kill%d", s.Map, s.Kills-s.RoundKills, s.RoundKills), name+" on "+cs2MapName(s.Map), now)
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

// Wins and achievements (Sam 12-15, 27.1): a clip each, kept on the PC (never
// auto-posted: a win is every other match). The clip's title starts with
// VICTORY or ACHIEVEMENT (clips/auto.go scores them).

// leagueWin: League's GameEnd event says "Win" as the nexus falls. Once a game.
func (o *Orchestrator) leagueWin(data *live.AllGameData, s snapshot.Snapshot, now time.Time) {
	if data == nil {
		return
	}
	for _, e := range data.Events.Events {
		if e.EventName != "GameEnd" || !strings.EqualFold(e.Result, "win") {
			continue
		}
		line := "VICTORY"
		if s.Me.ChampName != "" {
			line += " as " + s.Me.ChampName
		}
		o.catchOnce(fmt.Sprintf("lol:win:%s:%.0f", s.Me.ChampKey, e.EventTime), line, now)
		return
	}
}

// cs2Win: the match's end screen with the member's side ahead, in the modes
// that are played to a score.
func (o *Orchestrator) cs2Win(s cs2.Summary, now time.Time) {
	if !s.Self || s.Phase != "gameover" || s.Mine <= s.Theirs {
		return
	}
	switch s.Mode {
	case "competitive", "premier", "wingman", "casual":
	default:
		return
	}
	o.catchOnce(fmt.Sprintf("cs2:win:%s:%d:%d", s.Map, s.Mine, s.Theirs),
		fmt.Sprintf("VICTORY on %s %d-%d", cs2MapName(s.Map), s.Mine, s.Theirs), now)
}

// dotaWin: the match is over and the member's team took it.
func (o *Orchestrator) dotaWin(s dota.Summary, now time.Time) {
	if !s.Won || s.Hero == "" {
		return
	}
	match := s.Match
	if match == "" {
		match = s.Hero
	}
	o.catchOnce("dota:"+match+":win", "VICTORY as "+dotaHeroName(s.Hero), now)
}

// steamAchievements: an achievement unlocked in the Steam game running now.
// Tick goroutine only.
func (o *Orchestrator) steamAchievements(now time.Time) {
	o.mu.Lock()
	on := o.onMoment != nil
	o.mu.Unlock()
	if !on {
		return
	}
	for _, name := range o.achievements.Check(steam.RunningAppID(), now) {
		o.caught("ACHIEVEMENT: " + name)
	}
}
