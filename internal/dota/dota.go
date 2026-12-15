// Package dota receives Dota 2's Game State Integration. A cfg file in the
// game's gamestate_integration folder makes Dota POST its state to a loopback
// port here; the app keeps the newest frame and forwards the useful blocks to
// glow.moe as they are (the site maps them, so the app stays a thin pipe).
//
// Dota only reads the cfg when launched with -gamestateintegration (a Steam
// launch option the player adds once); the app can't set that for them.
package dota

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/glow-moe/glow-collector/internal/gsi"
	"github.com/glow-moe/glow-collector/internal/jsonx"
	"github.com/glow-moe/glow-collector/internal/steam"
)

// AppID is Dota 2 on Steam.
const AppID = 570

// Addr is the fixed loopback address the cfg points the game at.
const Addr = "127.0.0.1:47101"

// keep are the GSI blocks sent on to glow.moe. "auth" (our token) and the
// "previously"/"added" diffs never leave the app. "wearables" is the hero's
// equipped cosmetics (item numbers), for the skin glow.moe shows.
var keep = map[string]bool{
	"provider": true, "map": true, "player": true, "hero": true, "abilities": true,
	"items": true, "draft": true, "buildings": true, "roshan": true, "events": true,
	"wearables": true,
}

// Install writes (or refreshes) the GSI cfg in the Dota install and returns
// the token Dota will send. "" + nil error means Dota isn't installed.
func Install() (string, error) {
	dir := steam.InstallDir(AppID)
	if dir == "" {
		return "", nil
	}
	cfgDir := filepath.Join(dir, "game", "dota", "cfg", "gamestate_integration")
	return gsi.WriteCfg(filepath.Join(cfgDir, gsi.CfgName), cfgText)
}

func cfgText(token string) string {
	return fmt.Sprintf(`"glow L!VE"
{
	"uri"		"http://%s/"
	"timeout"	"5.0"
	"buffer"	"0.5"
	"throttle"	"1.0"
	"heartbeat"	"10.0"
	"data"
	{
		"provider"	"1"
		"map"		"1"
		"player"	"1"
		"hero"		"1"
		"abilities"	"1"
		"items"		"1"
		"draft"		"1"
		"buildings"	"1"
		"roshan"	"1"
		"events"	"1"
		"wearables"	"1"
		"minimap"	"0"
		"couriers"	"0"
		"neutralitems"	"0"
	}
	"auth"
	{
		"token"	"%s"
	}
}
`, Addr, token)
}

// Receiver holds the newest frame Dota sent.
type Receiver = gsi.Receiver

// Listen starts the loopback receiver for frames carrying token.
func Listen(token string) (*Receiver, error) { return gsi.Listen(Addr, token, keepFrame) }

// accept checks the token and keeps only the blocks glow.moe gets.
func keepFrame(in map[string]json.RawMessage) (json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	for k, v := range in {
		if keep[k] {
			out[k] = v
		}
	}
	return json.Marshal(out)
}

// Summary is what the app itself reads from a frame (status line + Discord).
type Summary struct {
	Playing bool   // in a match you play (not menus, not spectating)
	Hero    string // internal key, "juggernaut"
	Level   int
	Kills   int
	Deaths  int
	Assists int
	Clock   int // seconds, negative before the horn
	Draft   bool
	// Streak is kills without dying (10 = Beyond Godlike); Match the match's id.
	Streak int
	Match  string
	// Won: the match is over and the member's team took it.
	Won bool
}

// Summarize reads a frame's basics.
func Summarize(frame json.RawMessage) Summary {
	var f struct {
		Map struct {
			GameState string `json:"game_state"`
			ClockTime int    `json:"clock_time"`
			MatchID   string `json:"matchid"`
			WinTeam   string `json:"win_team"`
		} `json:"map"`
		Player struct {
			Activity   string `json:"activity"`
			TeamName   string `json:"team_name"`
			KillStreak int    `json:"kill_streak"`
			Kills      int    `json:"kills"`
			Deaths     int    `json:"deaths"`
			Assists    int    `json:"assists"`
		} `json:"player"`
		Hero struct {
			Name  string `json:"name"`
			Level int    `json:"level"`
		} `json:"hero"`
	}
	if jsonx.Unmarshal(frame, &f) != nil {
		return Summary{}
	}
	s := Summary{Kills: f.Player.Kills, Deaths: f.Player.Deaths, Assists: f.Player.Assists, Level: f.Hero.Level, Clock: f.Map.ClockTime, Streak: f.Player.KillStreak, Match: f.Map.MatchID}
	if len(f.Hero.Name) > len("npc_dota_hero_") && f.Hero.Name[:len("npc_dota_hero_")] == "npc_dota_hero_" {
		s.Hero = f.Hero.Name[len("npc_dota_hero_"):]
	}
	if f.Map.GameState == "DOTA_GAMERULES_STATE_POST_GAME" && f.Player.TeamName != "" && f.Map.WinTeam == f.Player.TeamName {
		s.Won = true
	}
	switch f.Map.GameState {
	case "DOTA_GAMERULES_STATE_HERO_SELECTION", "DOTA_GAMERULES_STATE_STRATEGY_TIME", "DOTA_GAMERULES_STATE_WAIT_FOR_PLAYERS_TO_LOAD":
		s.Draft = true
		s.Playing = f.Player.Activity == "playing"
	case "DOTA_GAMERULES_STATE_PRE_GAME", "DOTA_GAMERULES_STATE_GAME_IN_PROGRESS", "DOTA_GAMERULES_STATE_TEAM_SHOWCASE":
		s.Playing = f.Player.Activity == "playing"
	}
	return s
}
