package orchestrator

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/glow-moe/glow-collector/internal/poster"
	"github.com/glow-moe/glow-collector/internal/steam"
)

func TestGlowServerActivity(t *testing.T) {
	s := steam.Snap{AppID: 550, Game: "Left 4 Dead 2", Detail: "In a campaign"}
	g := poster.GlowServer{AppID: 550, Map: "Dark Carnival, part 1", Mode: "Campaign", Players: 5, Max: 8, URL: "https://glow.moe/help/game-servers?s=rpc#server-27018"}

	a := tagGlowButtons(glowServerActivity(steamActivity(s, "neko", "", true), g, s.Game, true))
	if a.Details != "On a Glow server" || a.State != "Dark Carnival, part 1 · Campaign" {
		t.Fatalf("lines: %q / %q", a.Details, a.State)
	}
	if a.Party == nil || a.Party.Size != [2]int{5, 8} {
		t.Fatalf("party: %+v", a.Party)
	}
	if len(a.Buttons) != 2 || a.Buttons[1].URL != g.URL {
		t.Fatalf("buttons: %+v", a.Buttons)
	}
	if b, _ := json.Marshal(a); !strings.Contains(string(b), `"party":{"id":"glow-server","size":[5,8]}`) {
		t.Fatalf("json: %s", b)
	}

	// Under glow's own app the game has to be in the text.
	if a := glowServerActivity(steamActivity(s, "neko", "", false), g, s.Game, false); a.Details != "Left 4 Dead 2 on a Glow server" {
		t.Fatalf("unnamed: %q", a.Details)
	}
	// The site doesn't know the map yet: Steam's own line stays, no odd count.
	if a := glowServerActivity(steamActivity(s, "", "", true), poster.GlowServer{AppID: 550}, s.Game, true); a.State != "In a campaign" || a.Party != nil || len(a.Buttons) != 0 {
		t.Fatalf("no map: %+v", a)
	}
}

func TestWithMapArt(t *testing.T) {
	s := steam.Snap{AppID: 550, Game: "Left 4 Dead 2"}
	base := steamActivity(s, "neko", "", true)
	cover := base.Assets.LargeImage
	g := poster.GlowServer{Map: "Dark Carnival, part 1", Art: "https://glow.moe/servers/maps/c2m1_highway.jpg"}
	if a := withMapArt(base, g); a.Assets.LargeImage != g.Art || a.Assets.LargeText != g.Map {
		t.Fatalf("art: %+v", a.Assets)
	}
	if base.Assets.LargeImage != cover {
		t.Fatal("changed the card it was given")
	}
	// No picture, or one from somewhere else: the game's cover stays.
	for _, art := range []string{"", "https://example.com/x.jpg"} {
		if a := withMapArt(base, poster.GlowServer{Map: "Dust 2", Art: art}); a.Assets.LargeImage != cover {
			t.Fatalf("%q: %+v", art, a.Assets)
		}
	}
}
