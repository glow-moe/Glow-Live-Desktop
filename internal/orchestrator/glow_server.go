package orchestrator

import (
	"strings"

	"github.com/glow-moe/glow-collector/internal/discord"
	"github.com/glow-moe/glow-collector/internal/poster"
)

// glowServerActivity turns a Steam game's Discord status into the one for a
// match on one of Glow's own game servers: that they're on it, the map, how
// many are on, and a button to join. Where the game is `named` the headline
// already says it, else the first line has to.
func glowServerActivity(a discord.Activity, g poster.GlowServer, game string, named bool) discord.Activity {
	a.Details = "On a Glow server"
	if !named && game != "" {
		a.Details = game + " on a Glow server"
	}
	if where := joinDots(g.Map, g.Mode); where != "" {
		a.State = atLeast2(where, a.State)
	}
	if a.State != "" && g.Players > 0 && g.Max >= g.Players {
		// Discord draws the count after the state line, so it needs one.
		a.Party = &discord.Party{ID: "glow-server", Size: [2]int{g.Players, g.Max}}
	}
	if strings.HasPrefix(g.URL, "https://glow.moe/") && len(a.Buttons) < 2 {
		a.Buttons = append(a.Buttons[:len(a.Buttons):len(a.Buttons)], discord.Button{Label: "Join this server", URL: g.URL})
	}
	return a
}
