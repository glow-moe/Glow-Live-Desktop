package orchestrator

import (
	"testing"
	"time"

	"github.com/glow-moe/glow-collector/internal/valorant"
)

func TestValorantRoundClips(t *testing.T) {
	o := &Orchestrator{}
	var ended []int
	var kept map[int]string
	o.onRound = func(_ string, n int) { ended = append(ended, n) }
	o.onRounds = func(_ string, k map[int]string) { kept = k }
	now := time.Unix(2000, 0)
	st := func(ally, foe int) *valorant.State {
		return &valorant.State{Phase: "INGAME", AllyScore: ally, FoeScore: foe, MapCode: "Ascent"}
	}
	o.valorantRounds(st(0, 0), "Ascent", now)
	o.valorantRounds(st(0, 0), "Ascent", now.Add(time.Second))
	o.valorantRounds(st(1, 0), "Ascent", now.Add(90*time.Second))
	o.valorantRounds(st(1, 1), "Ascent", now.Add(180*time.Second))
	o.valorantRounds(st(2, 1), "Ascent", now.Add(270*time.Second))
	if len(ended) != 3 || ended[0] != 1 || ended[2] != 3 {
		t.Fatalf("rounds %v", ended)
	}
	// The last match's details (before this one began): ignored.
	o.valorantKeep(&valorant.Final{EndedAt: now.Add(-time.Hour).UnixMilli()})
	if kept != nil {
		t.Fatal("an older match's details were used")
	}
	o.valorantKeep(&valorant.Final{EndedAt: now.Add(time.Hour).UnixMilli(), Rounds: []valorant.FinalRound{
		{N: 1, Kills: 5}, {N: 2, Kills: 1}, {N: 3, Kills: 3, Clutch: 3}, {N: 4, Kills: 4}, {N: 5, Kills: 3}, {N: 6},
	}})
	want := map[int]string{1: "ACE on Ascent", 2: "KILL on Ascent", 3: "CLUTCH 1v3 on Ascent", 4: "4K on Ascent", 5: "3K on Ascent"}
	if len(kept) != len(want) {
		t.Fatalf("kept %v", kept)
	}
	for n, title := range want {
		if kept[n] != title {
			t.Fatalf("round %d = %q, want %q", n, kept[n], title)
		}
	}
	// Sorted once: the same details again change nothing; a new match starts over.
	kept = nil
	o.valorantKeep(&valorant.Final{EndedAt: now.Add(2 * time.Hour).UnixMilli()})
	if kept != nil {
		t.Fatal("sorted twice")
	}
	ended = nil
	o.valorantRounds(st(0, 0), "Bind", now.Add(2*time.Hour))
	o.valorantRounds(st(0, 1), "Bind", now.Add(2*time.Hour+time.Minute))
	if len(ended) != 1 || ended[0] != 1 {
		t.Fatalf("next match %v", ended)
	}
}

// A win: the last round is the VICTORY clip, put aside as the match ends when
// the score never moved for it.
func TestValorantVictoryRound(t *testing.T) {
	o := &Orchestrator{}
	var ended []int
	var kept map[int]string
	o.onRound = func(_ string, n int) { ended = append(ended, n) }
	o.onRounds = func(_ string, k map[int]string) { kept = k }
	now := time.Unix(5000, 0)
	st := func(phase string, ally, foe int) *valorant.State {
		return &valorant.State{Phase: phase, AllyScore: ally, FoeScore: foe}
	}
	o.valorantRounds(st("INGAME", 0, 0), "Bind", now)
	o.valorantRounds(st("INGAME", 1, 0), "Bind", now.Add(90*time.Second))
	o.valorantRounds(st("INGAME", 1, 1), "Bind", now.Add(180*time.Second))
	// The end screen went before the score said 2-1.
	o.valorantRounds(st("MENUS", 1, 1), "Bind", now.Add(260*time.Second))
	o.valorantRounds(st("MENUS", 1, 1), "Bind", now.Add(262*time.Second))
	if len(ended) != 3 || ended[2] != 3 {
		t.Fatalf("rounds %v", ended)
	}
	final := &valorant.Final{
		EndedAt: now.Add(time.Hour).UnixMilli(),
		Teams:   []valorant.FinalTeam{{Team: "Blue", Won: true}, {Team: "Red"}},
		Players: []valorant.FinalPlayer{{Team: "Red"}, {Team: "Blue", Self: true}},
		Rounds:  []valorant.FinalRound{{N: 1, Won: true, Kills: 5}, {N: 2}, {N: 3, Won: true, Kills: 1}},
	}
	o.valorantKeep(final)
	if kept[1] != "ACE on Bind" || kept[3] != "VICTORY on Bind" || len(kept) != 2 {
		t.Fatalf("kept %v", kept)
	}

	// The score moved for the last round just before the end: no second save,
	// and a loss keeps no VICTORY.
	o2 := &Orchestrator{}
	ended, kept = nil, nil
	o2.onRound = func(_ string, n int) { ended = append(ended, n) }
	o2.onRounds = func(_ string, k map[int]string) { kept = k }
	o2.valorantRounds(st("INGAME", 0, 0), "Bind", now)
	o2.valorantRounds(st("INGAME", 0, 1), "Bind", now.Add(90*time.Second))
	o2.valorantRounds(st("MENUS", 0, 1), "Bind", now.Add(95*time.Second))
	if len(ended) != 1 {
		t.Fatalf("rounds %v", ended)
	}
	final.Players = []valorant.FinalPlayer{{Team: "Red", Self: true}}
	final.Rounds = []valorant.FinalRound{{N: 1}}
	o2.valorantKeep(final)
	if len(kept) != 0 {
		t.Fatalf("a loss kept %v", kept)
	}
}
