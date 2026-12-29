package clips

import (
	"testing"
	"time"
)

func TestExperienceName(t *testing.T) {
	for in, want := range map[string]string{
		"[UPD 12] Blox Fruits":                "Blox Fruits",
		"[FREE 🎁] Blox Fruits":                "Blox Fruits",
		"[🎄] [X2] Speed Run 4":                "Speed Run 4",
		"⚡Ninja Legends":                      "Ninja Legends",
		"PLS DONATE 💸":                        "PLS DONATE",
		"Driving Empire [🎁WINTERFEST EVENT🎄]": "Driving Empire [🎁WINTERFEST EVENT🎄]",
		"+1 Jump Every Second":                "+1 Jump Every Second",
		"Brookhaven 🏡RP":                      "Brookhaven 🏡RP",
		"🎁🎁":                                  "",
		"Roblox":                              "Roblox",
		"ブロックス":                               "ブロックス",
	} {
		if got := experienceName(in); got != want {
			t.Errorf("experienceName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRobloxClipName(t *testing.T) {
	m := New()
	m.game, m.gameName = "roblox", "[UPD] Blox Fruits"
	if g, n := m.clipGameLocked(), m.clipNameLocked(); g != "roblox" || n != "Blox Fruits" {
		t.Errorf("game %q, name %q", g, n)
	}
	m.gameName = "Roblox" // not named yet
	if n := m.clipNameLocked(); n != "roblox" {
		t.Errorf("unnamed: %q", n)
	}
	m.gameName = "Blox Fruits"
	for off, want := range map[string]bool{"roblox": true, "Blox Fruits": true, "Brookhaven": false} {
		m.set.OffGames = []string{off}
		if m.offLocked() != want {
			t.Errorf("off by %q = %v", off, !want)
		}
	}
	// The clip key between two games: the game just left.
	m.Follow(false, "", "", false)
	if n, src := m.filedLocked(); n != "Blox Fruits" || src != "roblox" {
		t.Errorf("between games: %q %q", n, src)
	}
	p := pendingSave{title: "BADGE: Welcome!", game: "Blox Fruits", source: "roblox", at: time.Date(2026, 12, 29, 20, 24, 3, 0, time.Local)}
	if id := clipID(p, t.TempDir()); id != "Blox_Fruits_Roblox_2026-12-29_20-24-03_BADGE_Welcome" {
		t.Errorf("file name %q", id)
	}
	if momentScore("BADGE: Ace steal") >= autoMin {
		t.Error("a badge would auto-post")
	}
}

func TestOnRoblox(t *testing.T) {
	for id, want := range map[string]string{
		"League_of_Legends_Wreck_the_Nexus_Roblox_2026-12-29_20-55-29_BADGE_Winner": "League of Legends: Wreck the Nexus (Roblox)",
		"League_2026-12-29_20-55-29_PENTAKILL":                                      "League of Legends: Wreck the Nexus",
	} {
		if got := postedGame(id, "League of Legends: Wreck the Nexus"); got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
	if got := postedGame("Roblox_2026-12-29_20-55-29", "roblox"); got != "Roblox" {
		t.Errorf("no game name: %q", got)
	}
}
