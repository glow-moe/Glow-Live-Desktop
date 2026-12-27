package orchestrator

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glow-moe/glow-collector/internal/cs2"
	"github.com/glow-moe/glow-collector/internal/discord"
	"github.com/glow-moe/glow-collector/internal/dota"
	"github.com/glow-moe/glow-collector/internal/fortnite"
	"github.com/glow-moe/glow-collector/internal/live"
	"github.com/glow-moe/glow-collector/internal/snapshot"
)

func TestMomentFlash(t *testing.T) {
	o := &Orchestrator{}
	now := time.Unix(1000, 0)
	base := discord.Activity{Details: "Mirage · 9 – 7", State: "18 / 9 / 3"}

	ace := cs2.Summary{Self: true, Mode: "competitive", Map: "de_mirage", Kills: 18, RoundKills: 5}
	o.cs2Ace(ace, now)
	if got := o.withFlash(base, now.Add(10*time.Second)).State; got != "ACE on Mirage" {
		t.Fatalf("flash = %q", got)
	}
	if got := o.withFlash(base, now.Add(31*time.Second)).State; got != "18 / 9 / 3" {
		t.Fatalf("after 30s = %q", got)
	}
	// The round-end frames are the same ace: no second flash.
	o.cs2Ace(ace, now.Add(40*time.Second))
	if got := o.withFlash(base, now.Add(45*time.Second)).State; got != "18 / 9 / 3" {
		t.Fatalf("repeat = %q", got)
	}
	// Casual has 10 a side: five kills there is no ace.
	o2 := &Orchestrator{}
	o2.cs2Ace(cs2.Summary{Self: true, Mode: "casual", Map: "de_mirage", Kills: 5, RoundKills: 5}, now)
	if o2.flash.text != "" {
		t.Fatal("casual flashed")
	}
}

func TestLeaguePentaFlash(t *testing.T) {
	o := &Orchestrator{}
	now := time.Unix(1000, 0)
	var s snapshot.Snapshot
	s.Me.RiotName, s.Me.ChampName, s.Me.ChampKey = "Melocet", "Ahri", "Ahri"
	s.Feed = []snapshot.FeedEvent{{Who: "Someone", Text: "Penta Kill", Time: "20:00"}}
	o.leaguePenta(s, now)
	if o.flash.text != "" {
		t.Fatal("someone else's penta flashed")
	}
	s.Feed = append(s.Feed, snapshot.FeedEvent{Who: "melocet", Text: "Penta Kill", Time: "24:10"})
	o.leaguePenta(s, now)
	if got := o.withFlash(discord.Activity{State: "x"}, now).State; got != "PENTA KILL as Ahri" {
		t.Fatalf("penta = %q", got)
	}
}

func TestLeagueStealAndAceFlash(t *testing.T) {
	now := time.Unix(1000, 0)
	var s snapshot.Snapshot
	s.Me.RiotName, s.Me.ChampName, s.Me.ChampKey = "Melocet", "Akali", "Akali"
	s.Feed = []snapshot.FeedEvent{{Who: "Melocet", Text: "stole Baron Nashor", Time: "25:10"}}
	o := &Orchestrator{}
	o.leaguePenta(s, now)
	if got := o.withFlash(discord.Activity{}, now).State; got != "BARON STEAL as Akali" {
		t.Fatalf("steal = %q", got)
	}
	s.Feed = []snapshot.FeedEvent{{Who: "Melocet", Text: "scored an Ace", Time: "26:00"}}
	o.leaguePenta(s, now.Add(40*time.Second))
	if got := o.withFlash(discord.Activity{}, now.Add(41*time.Second)).State; got != "ACE as Akali" {
		t.Fatalf("ace = %q", got)
	}
	if stealLine("stole a Cloud Drake") != "DRAGON STEAL" || stealLine("stole the Elder Dragon") != "ELDER STEAL" {
		t.Fatal("steal lines")
	}
}

// caughtList collects what goes to the clip buffer.
func caughtList(o *Orchestrator) *[]string {
	var got []string
	o.onMoment = func(text string) { got = append(got, text) }
	return &got
}

func TestLeagueMultiKills(t *testing.T) {
	o := &Orchestrator{}
	got := caughtList(o)
	now := time.Unix(1000, 0)
	var s snapshot.Snapshot
	s.Me.RiotName, s.Me.ChampName, s.Me.ChampKey = "Melocet", "Ahri", "Ahri"
	s.Feed = []snapshot.FeedEvent{
		{Who: "Melocet", Text: "Double Kill", Time: "12:01"},
		{Who: "Melocet", Text: "Triple Kill", Time: "12:04"},
		{Who: "Melocet", Text: "Quadra Kill", Time: "12:06"},
		{Who: "Someone", Text: "Double Kill", Time: "12:30"},
	}
	o.leaguePenta(s, now)
	o.leaguePenta(s, now.Add(time.Second)) // the same feed again: nothing new
	want := []string{"DOUBLE KILL as Ahri", "TRIPLE KILL as Ahri", "QUADRA KILL as Ahri"}
	if len(*got) != 3 || (*got)[0] != want[0] || (*got)[1] != want[1] || (*got)[2] != want[2] {
		t.Fatalf("caught %v", *got)
	}
	// Only the quadra shows on Discord.
	if o.flash.text != "QUADRA KILL as Ahri" {
		t.Fatalf("flash %q", o.flash.text)
	}
}

func TestCS2MultiKills(t *testing.T) {
	o := &Orchestrator{}
	got := caughtList(o)
	now := time.Unix(1000, 0)
	r := cs2.Summary{Self: true, Mode: "premier", Map: "de_mirage", Kills: 13, RoundKills: 3}
	o.cs2Ace(r, now)
	r.Kills, r.RoundKills = 14, 4
	o.cs2Ace(r, now.Add(5*time.Second))
	r.Kills, r.RoundKills = 15, 5
	o.cs2Ace(r, now.Add(9*time.Second))
	o.cs2Ace(r, now.Add(12*time.Second)) // round-end frames
	if len(*got) != 3 || (*got)[0] != "3K on Mirage" || (*got)[1] != "4K on Mirage" || (*got)[2] != "ACE on Mirage" {
		t.Fatalf("caught %v", *got)
	}
	o.cs2Ace(cs2.Summary{Self: true, Mode: "premier", Map: "de_mirage", Kills: 17, RoundKills: 2}, now.Add(time.Minute))
	if len(*got) != 3 {
		t.Fatal("two kills is no big play")
	}
}

func TestDotaMultiKills(t *testing.T) {
	o := &Orchestrator{}
	got := caughtList(o)
	now := time.Unix(1000, 0)
	feed := func(kills, clock int) {
		o.dotaMulti(dota.Summary{Hero: "pudge", Match: "m1", Kills: kills, Clock: clock}, now)
	}
	feed(2, 600) // the app started mid-match: counts from here
	feed(3, 700)
	feed(4, 710) // double
	feed(5, 720) // triple
	feed(6, 800) // too late: a new run
	feed(7, 805)
	feed(9, 810) // two at once: ultra kill... then rampage
	feed(10, 815)
	if len(*got) < 5 || (*got)[0] != "KILL as Pudge" || (*got)[1] != "DOUBLE KILL as Pudge" || (*got)[2] != "TRIPLE KILL as Pudge" {
		t.Fatalf("caught %v", *got)
	}
	last := (*got)[len(*got)-1]
	if last != "RAMPAGE as Pudge" {
		t.Fatalf("last %q (all %v)", last, *got)
	}
	if o.flash.text != "RAMPAGE as Pudge" {
		t.Fatalf("flash %q", o.flash.text)
	}
}

func TestLeagueAramAceIsNoClip(t *testing.T) {
	o := &Orchestrator{}
	got := caughtList(o)
	var s snapshot.Snapshot
	s.Me.RiotName, s.Me.ChampName, s.Me.ChampKey = "Nazy", "Taric", "Taric"
	s.MapName = "Howling Abyss"
	s.Feed = []snapshot.FeedEvent{{Who: "Nazy", Text: "scored an Ace", Time: "5:02"}, {Who: "Nazy", Text: "Double Kill", Time: "5:02"}}
	o.leaguePenta(s, time.Unix(1000, 0))
	if len(*got) != 1 || (*got)[0] != "DOUBLE KILL as Taric" || o.flash.text != "" {
		t.Fatalf("caught %v flash %q", *got, o.flash.text)
	}
}

func TestWinClips(t *testing.T) {
	var got []string
	o := &Orchestrator{onMoment: func(s string) { got = append(got, s) }}
	now := time.Now()
	data := &live.AllGameData{}
	data.Events.Events = []live.Event{{EventName: "GameStart"}, {EventName: "GameEnd", EventTime: 1834, Result: "Win"}}
	snap := snapshot.Snapshot{}
	snap.Me.ChampName, snap.Me.ChampKey = "Ahri", "Ahri"
	o.leagueWin(data, snap, now)
	o.leagueWin(data, snap, now.Add(time.Second)) // the next frames
	lose := &live.AllGameData{}
	lose.Events.Events = []live.Event{{EventName: "GameEnd", EventTime: 900, Result: "Lose"}}
	o.leagueWin(lose, snap, now)

	o.cs2Win(cs2.Summary{Self: true, Phase: "gameover", Mode: "premier", Map: "de_dust2", Mine: 13, Theirs: 9}, now)
	o.cs2Win(cs2.Summary{Self: true, Phase: "gameover", Mode: "premier", Map: "de_dust2", Mine: 13, Theirs: 9}, now)
	o.cs2Win(cs2.Summary{Self: true, Phase: "gameover", Mode: "competitive", Map: "de_mirage", Mine: 7, Theirs: 13}, now)
	o.cs2Win(cs2.Summary{Self: true, Phase: "live", Mode: "premier", Map: "de_inferno", Mine: 12, Theirs: 3}, now)
	o.cs2Win(cs2.Summary{Self: true, Phase: "gameover", Mode: "deathmatch", Map: "de_inferno", Mine: 50, Theirs: 3}, now)

	o.dotaWin(dota.Summary{Hero: "pudge", Match: "77", Won: true}, now)
	o.dotaWin(dota.Summary{Hero: "pudge", Match: "77", Won: true}, now)
	o.dotaWin(dota.Summary{Hero: "lina", Match: "78"}, now)

	want := []string{"VICTORY as Ahri", "VICTORY on Dust II 13-9", "VICTORY as Pudge"}
	if len(got) != len(want) {
		t.Fatalf("caught %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("caught %v, want %v", got, want)
		}
	}
}

func TestDotaWonFromFrame(t *testing.T) {
	frame := []byte(`{"map":{"game_state":"DOTA_GAMERULES_STATE_POST_GAME","win_team":"radiant","matchid":"9"},"player":{"team_name":"radiant","activity":"playing"},"hero":{"name":"npc_dota_hero_lina"}}`)
	if s := dota.Summarize(frame); !s.Won || s.Playing {
		t.Fatalf("won %v playing %v", s.Won, s.Playing)
	}
	lost := []byte(`{"map":{"game_state":"DOTA_GAMERULES_STATE_POST_GAME","win_team":"dire"},"player":{"team_name":"radiant"},"hero":{"name":"npc_dota_hero_lina"}}`)
	if dota.Summarize(lost).Won {
		t.Fatal("a loss is no win")
	}
}

func TestLeagueKills(t *testing.T) {
	o := &Orchestrator{}
	got := caughtList(o)
	now := time.Unix(1000, 0)
	var s snapshot.Snapshot
	s.Me.RiotName, s.Me.ChampName, s.Me.ChampKey = "Melocet", "Ahri", "Ahri"
	d := &live.AllGameData{}
	d.GameData.GameTime = 700
	d.Events.Events = []live.Event{
		{EventID: 3, EventName: "ChampionKill", EventTime: 200, KillerName: "Melocet", VictimName: "Zed"}, // before the app opened
		{EventID: 8, EventName: "ChampionKill", EventTime: 695, KillerName: "Someone", VictimName: "Melocet"},
		{EventID: 9, EventName: "ChampionKill", EventTime: 698, KillerName: "melocet", VictimName: "Zed"},
	}
	o.leagueKills(d, s, now)
	o.leagueKills(d, s, now.Add(time.Second)) // the same events again
	if len(*got) != 1 || (*got)[0] != "KILL as Ahri" || o.flash.text != "" {
		t.Fatalf("caught %v flash %q", *got, o.flash.text)
	}
}

func TestCS2Kills(t *testing.T) {
	o := &Orchestrator{}
	got := caughtList(o)
	now := time.Unix(1000, 0)
	for i := 1; i <= 3; i++ {
		o.cs2Kills(cs2.Summary{Self: true, Mode: "premier", Map: "de_mirage", Kills: 4 + i, RoundKills: i}, now)
		o.cs2Kills(cs2.Summary{Self: true, Mode: "premier", Map: "de_mirage", Kills: 4 + i, RoundKills: i}, now)
	}
	o.cs2Kills(cs2.Summary{Self: false, Mode: "premier", Map: "de_mirage", Kills: 9, RoundKills: 1}, now) // spectating
	o.cs2Kills(cs2.Summary{Self: true, Mode: "deathmatch", Map: "de_mirage", Kills: 1, RoundKills: 1}, now)
	if len(*got) != 2 || (*got)[0] != "KILL on Mirage" || (*got)[1] != "2K on Mirage" {
		t.Fatalf("caught %v", *got)
	}
}

func TestFortniteKills(t *testing.T) {
	o := &Orchestrator{}
	var got []string
	now := time.Unix(1000, 0)
	o.OnMomentAt(func(s string, at time.Time) { got = append(got, fmt.Sprintf("%s %d", s, int(now.Sub(at).Seconds()))) })
	at := func(ago int) fortnite.Elim { return fortnite.Elim{At: now.Add(-time.Duration(ago) * time.Second)} }
	o.fortniteKills([]fortnite.Elim{at(300), at(40), at(20), at(12)}, now) // the first was before the app looked
	o.fortniteKills([]fortnite.Elim{at(5)}, now)
	if strings.Join(got, ",") != "KILL 40,KILL 20,DOUBLE KILL 12,TRIPLE KILL 5" {
		t.Fatalf("caught %v", got)
	}
}
