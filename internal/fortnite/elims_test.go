package fortnite

import (
	"strings"
	"testing"
	"time"
)

// The lines of a real unranked match, shortened: the screen being built, two
// eliminations, then going out and watching someone.
func TestElims(t *testing.T) {
	const load = "[2026.12.28-15.46.07:090][697]LogLoad: LoadMap: 1.2.3.4:9090/Vega_Map/Maps/Vega_Terrain?x\n"
	const phase = "[2026.12.28-15.47.18:000][ 10]LogBattleRoyaleGamePhaseLogic: HandleGamePhaseChanged. OldPhase = EAthenaGamePhase::Setup. NewPhase = EAthenaGamePhase::"
	count := func(at string) string {
		return "[2026.12.28-15." + at + "][ 10]LogTemp: Error: Playlist Not ranked mode\n"
	}
	built := func(at string) string {
		return count(at) + "[2026.12.28-15." + at + "][ 10]LogWidgetSlotting: [WidgetSlottingLeak] Registry AddWidgetHost: host=WBP_BRGameUI_GameStatus_C_1 tag=Hud.Athena.Habanero.RankedKills totalEntries=11\n"
	}
	var s State
	s.feed(strings.NewReader(load + phase + "Warmup\n" + built("46.47:704") + phase + "SafeZones\n" +
		count("49.06:011") + count("49.37:747") + built("50.00:100") +
		"[2026.12.28-15.53.25:000][ 10]LogFort: (Show Death Spectator Menu)\n" + count("53.40:000")))
	utc := func(i int) string { return s.elims[i].UTC().Format("15:04:05.000") }
	if len(s.elims) != 2 || s.elims[0].Location() != time.Local || utc(0) != "15:49:06.011" || utc(1) != "15:49:37.747" {
		t.Fatalf("elims = %v", s.elims)
	}
}
