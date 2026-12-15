package dota

import (
	"github.com/glow-moe/glow-collector/internal/gsi"
	"strings"
	"testing"
)

const frame = `{
 "provider": {"name": "Dota 2", "appid": 570},
 "map": {"matchid": "7842119045", "game_state": "DOTA_GAMERULES_STATE_GAME_IN_PROGRESS", "clock_time": 1884, "daytime": false},
 "player": {"steamid": "76561190000000000", "accountid": "123", "activity": "playing", "kills": 9, "deaths": 2, "assists": 7},
 "hero": {"name": "npc_dota_hero_juggernaut", "level": 18},
 "auth": {"token": "0123456789abcdef0123456789abcdef"},
 "previously": {"hero": {"level": 17}},
 "wearables": {"wearable0": 9741, "style0": 1}
}`

func TestAccept(t *testing.T) {
	r := gsi.New("0123456789abcdef0123456789abcdef", keepFrame)
	out, err := r.Accept([]byte(frame))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, gone := range []string{"auth", "0123456789abcdef", "previously"} {
		if strings.Contains(s, gone) {
			t.Errorf("%q should not be forwarded: %s", gone, s)
		}
	}
	if !strings.Contains(s, "npc_dota_hero_juggernaut") {
		t.Errorf("hero missing: %s", s)
	}
	if !strings.Contains(s, `"wearable0":9741`) {
		t.Errorf("the hero's cosmetics should be forwarded: %s", s)
	}
	if _, err := (gsi.New("ffffffffffffffffffffffffffffffff", keepFrame)).Accept([]byte(frame)); err == nil {
		t.Error("a wrong token must be refused")
	}
}

func TestSummarize(t *testing.T) {
	s := Summarize([]byte(frame))
	if !s.Playing || s.Draft || s.Hero != "juggernaut" || s.Kills != 9 || s.Level != 18 || s.Clock != 1884 {
		t.Fatalf("%+v", s)
	}
	spec := strings.Replace(frame, `"activity": "playing"`, `"activity": "menu"`, 1)
	if Summarize([]byte(spec)).Playing {
		t.Error("menus / spectating are not playing")
	}
}

func TestCfg(t *testing.T) {
	c := cfgText("0123456789abcdef0123456789abcdef")
	if !strings.Contains(c, "\"wearables\"\t\"1\"") {
		t.Fatal("the cfg should ask Dota for wearables")
	}
	if !strings.Contains(c, `"uri"		"http://127.0.0.1:47101/"`) || gsi.TokenRE.FindStringSubmatch(c)[1] != "0123456789abcdef0123456789abcdef" {
		t.Fatal(c)
	}
}

func TestSummarizeStreak(t *testing.T) {
	s := Summarize([]byte(`{"map":{"game_state":"DOTA_GAMERULES_STATE_GAME_IN_PROGRESS","matchid":"7712"},"player":{"activity":"playing","kill_streak":10,"kills":12},"hero":{"name":"npc_dota_hero_juggernaut"}}`))
	if s.Streak != 10 || s.Match != "7712" || !s.Playing {
		t.Fatalf("summary: %+v", s)
	}
}
