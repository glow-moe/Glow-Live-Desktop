package orchestrator

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

const mirrorsBody = `{"games":{
  "anime":{"live":true,"snapshot":{"title":"Frieren","episode":7,"poster":"https://x/p.jpg"}},
  "splitcraft":{"live":true,"snapshot":{"game":"splitcraft","name":"Melocet","uuid":"cd0967da-b198-4c8b-bcf3-f73172c7bd78","group":"vipplus","world":"world_nether","platform":"java","sessionStartedAt":1758300000,"afk":true,"server":{"name":"SplitCraft","online":12}}}
}}`

// Both mirrors ride one request, and each side parses into its own snapshot.
func TestFetchMirrorsParsesBothSources(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(mirrorsBody))
	}))
	defer srv.Close()

	m, ok := fetchMirrors(srv.URL+"/api/live/ingest", "cuid123")
	if !ok {
		t.Fatal("fetchMirrors failed against a 200 server")
	}
	if path != "/api/live/read?u=cuid123&games=anime,manga,music,splitcraft" {
		t.Fatalf("request path = %q", path)
	}
	if !m.animeOK || m.anime.Title != "Frieren" || m.anime.Episode != 7 {
		t.Fatalf("anime = %+v ok=%v", m.anime, m.animeOK)
	}
	if !m.splitOK || m.split.World != "world_nether" || m.split.Group != "vipplus" || m.split.Server.Online != 12 || !m.split.AFK || m.split.UUID == "" {
		t.Fatalf("splitcraft = %+v ok=%v", m.split, m.splitOK)
	}
}

// An idle source is just ok=false; a failed request is nothing live at all.
func TestFetchMirrorsIdleAndFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"games":{"anime":{"live":false,"snapshot":null},"splitcraft":{"live":false,"snapshot":null}}}`))
	}))
	defer srv.Close()
	m, ok := fetchMirrors(srv.URL+"/api/live/ingest", "u")
	if !ok || m.animeOK || m.splitOK {
		t.Fatalf("idle: ok=%v anime=%v split=%v", ok, m.animeOK, m.splitOK)
	}

	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer down.Close()
	if _, ok := fetchMirrors(down.URL+"/api/live/ingest", "u"); ok {
		t.Fatal("a 503 must not count as a successful read")
	}
}

// The orchestrator reads the mirrors once per window, not once per tick: the
// 1.5s tick used to turn into a request per second on glow.moe.
func TestReadMirrorsIsThrottled(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(mirrorsBody))
	}))
	defer srv.Close()

	o := &Orchestrator{}
	endpoint := srv.URL + "/api/live/ingest"
	for i := 0; i < 20; i++ {
		m := o.readMirrors(endpoint, "u")
		if !m.splitOK {
			t.Fatalf("tick %d lost the cached SplitCraft session", i)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("20 ticks inside one window made %d requests, want 1", n)
	}

	// Age the cache past the window: exactly one more read.
	o.mu.Lock()
	o.mirrorsAt = time.Now().Add(-mirrorEvery - time.Second)
	o.mu.Unlock()
	o.readMirrors(endpoint, "u")
	o.readMirrors(endpoint, "u")
	if n := hits.Load(); n != 2 {
		t.Fatalf("after the window expired: %d requests, want 2", n)
	}
}

func TestSplitcraftActivityText(t *testing.T) {
	var s splitSnap
	s.Name, s.World, s.Group, s.SessionStartedAt = "Melocet", "world_nether", "vipplus", 1758300000
	s.Server.Name, s.Server.Online = "SplitCraft", 12

	// Shared glow app: the first line has to name the server.
	appSplitcraft = ""
	a := splitcraftActivity(s, "melocet")
	if a.Details != "Playing on SplitCraft" || a.State != "Floralia · Nether · Nebula · on Java" {
		t.Fatalf("details=%q state=%q", a.Details, a.State)
	}
	if a.Timestamps == nil || a.Timestamps.Start != 1758300000000 {
		t.Fatalf("seconds must become milliseconds: %+v", a.Timestamps)
	}
	if a.Assets == nil || a.Assets.LargeImage != "https://splitcraft.net/api/skin/Melocet.png?size=256" || a.Assets.LargeText != "Melocet" || a.Assets.SmallImage != splitcraftImage {
		t.Fatalf("assets = %+v", a.Assets)
	}
	if len(a.Buttons) != 2 || a.Buttons[0].Label != "Watch me live on Glow" || a.Buttons[0].URL != "https://glow.moe/melocet/splitcraft" || a.Buttons[1].Label != "Visit SplitCraft" {
		t.Fatalf("buttons = %+v", a.Buttons)
	}

	// Dedicated SplitCraft app: the headline is the app, the lines are place + crowd.
	appSplitcraft = "123"
	defer func() { appSplitcraft = "" }()
	b := splitcraftActivity(s, "")
	if b.Details != "Floralia · Nether · Nebula" || b.State != "on Java · 12 online" {
		t.Fatalf("dedicated app: details=%q state=%q", b.Details, b.State)
	}
	// The plugin's device wins over the edition; an unknown device falls back.
	s.Device, s.Platform = "playstation", "bedrock"
	if c := splitcraftActivity(s, ""); c.State != "on PlayStation · 12 online" {
		t.Fatalf("device line = %q", c.State)
	}
	s.Device = ""
	if d := splitcraftDevice(s); d != "Bedrock" {
		t.Fatalf("edition fallback = %q", d)
	}
	s.Device, s.Platform = "", "java"
	if len(b.Buttons) != 1 || b.Buttons[0].Label != "Visit SplitCraft" {
		t.Fatalf("buttons without a username = %+v", b.Buttons)
	}

	// The uuid wins over the name for the skin; Bedrock gets the server mark.
	s.UUID = "CD0967DA-B198-4C8B-BCF3-F73172C7BD78"
	if img := splitcraftSkin(s); img != "https://splitcraft.net/api/skin/cd0967dab1984c8bbcf3f73172c7bd78.png?size=256" {
		t.Fatalf("skin by uuid = %q", img)
	}
	// Bedrock with a Floodgate uuid still renders (splitcraft.net asks Geyser);
	// without a uuid the prefixed Bedrock name never reaches a URL.
	s.Platform = "bedrock"
	if img := splitcraftSkin(s); img != "https://splitcraft.net/api/skin/cd0967dab1984c8bbcf3f73172c7bd78.png?size=256" {
		t.Fatalf("bedrock skin by uuid = %q", img)
	}
	if img := splitcraftSkin(splitSnap{Name: "Melocet", Platform: "bedrock"}); img != splitcraftImage {
		t.Fatalf("bedrock skin without uuid = %q", img)
	}
	if img := splitcraftSkin(splitSnap{Name: "not a name!"}); img != splitcraftImage {
		t.Fatalf("odd name must not reach a URL: %q", img)
	}

	// One-character text would make Discord drop the whole activity.
	if one := splitcraftActivity(splitSnap{World: "x", Name: "Q"}, ""); one.Details != "Playing on SplitCraft" || one.Assets.LargeText != "SplitCraft" {
		t.Fatalf("one-char guard: details=%q largeText=%q", one.Details, one.Assets.LargeText)
	}

	s.Platform = "java" // back from the Bedrock skin case above
	if d := splitcraftDetail(s); d != "SplitCraft · Floralia · Nether · Nebula · on Java" {
		t.Fatalf("detail = %q", d)
	}
	s.AFK = true
	if st := splitcraftState(s); st != "AFK · Nebula" {
		t.Fatalf("afk state = %q", st)
	}
	s.AFK = false
	// No rank, no world, no server name: still a sane line.
	if d := splitcraftDetail(splitSnap{}); d != "SplitCraft · on Java" {
		t.Fatalf("empty detail = %q", d)
	}
}

// Store ranks read by their Season 2 names; any other rank still reads as its
// badge, including ones added after this build.
func TestSplitcraftGroupLabels(t *testing.T) {
	cases := map[string]string{
		"": "", "vip": "Star", "vipplus": "Nebula", "VIP+": "Nebula", "mvp": "Galaxy", "creator": "Creator",
		"mvpplus": "MVP+", "insane": "INSANE", "hardcore": "HARDCORE", "glowplus": "Glow+", "GlowPlus": "Glow+", "glow_plus": "Glow+", "legend_plus": "LEGEND+",
	}
	for in, want := range cases {
		if got := splitcraftGroup(in); got != want {
			t.Errorf("splitcraftGroup(%q) = %q, want %q", in, got, want)
		}
	}
}

// Both seasons' worlds, the lobby and every Base Build line read the way the
// web page shows them; a custom world keeps its name.
func TestSplitcraftWorldLabels(t *testing.T) {
	cases := map[string]string{
		"world":                                 "Floralia",
		"world_nether":                          "Floralia · Nether",
		"world_the_end":                         "The End",
		"s2_world":                              "Celestia",
		"s2_world_nether":                       "Celestia · Nether",
		"spawn_s2":                              "Lobby",
		"Base Build":                            "Base Build",
		"Base Build · Lobby":                    "Base Build · Lobby",
		"Base Build · mansion · waiting":        "Base Build · Mansion · waiting",
		"Base Build · resort · watching":        "Base Build · Resort · watching",
		"Base Build · World · Human":            "Base Build · World · Human",
		"Base Build · orphanage · Zombie":       "Base Build · Orphanage · Zombie",
		"Base Build · orphanage · Alpha zombie": "Base Build · Orphanage · Alpha zombie",
		"sky_block":                             "sky block",
		"resource_nether":                       "Nether",
		"":                                      "",
	}
	for in, want := range cases {
		if got := splitcraftWorld(in); got != want {
			t.Errorf("splitcraftWorld(%q) = %q, want %q", in, got, want)
		}
	}
	// The Discord lines read "Celestia · Nebula" and "Base Build · Orphanage · Zombie".
	appSplitcraft = "123"
	defer func() { appSplitcraft = "" }()
	if a := splitcraftActivity(splitSnap{World: "s2_world", Group: "vipplus"}, ""); a.Details != "Celestia · Nebula" {
		t.Errorf("celestia details = %q", a.Details)
	}
	if a := splitcraftActivity(splitSnap{World: "Base Build · orphanage · Zombie"}, ""); a.Details != "Base Build · Orphanage · Zombie" {
		t.Errorf("base build details = %q", a.Details)
	}
	// AFK still wins over the place.
	if st := splitcraftState(splitSnap{World: "Base Build · mansion · Human", AFK: true, Group: "mvp"}); st != "AFK · Galaxy" {
		t.Errorf("afk state = %q", st)
	}
}

// glow's display names (from the splitcraft.net manifest) win over the
// built-in ones; either half missing falls back on its own.
func TestSplitcraftDisplayNames(t *testing.T) {
	s := splitSnap{World: "s3_world", Group: "vip"}
	s.Display.World, s.Display.Rank = "Aurora", "Comet"
	if st := splitcraftState(s); st != "Aurora · Comet" {
		t.Errorf("display state = %q", st)
	}
	s.Display.Rank = ""
	if st := splitcraftState(s); st != "Aurora · Star" {
		t.Errorf("rank fallback = %q", st)
	}
	s.Display.World, s.Display.Rank = "", "Comet"
	if st := splitcraftState(s); st != "s3 world · Comet" {
		t.Errorf("world fallback = %q", st)
	}
	s.AFK = true
	if st := splitcraftState(s); st != "AFK · Comet" {
		t.Errorf("afk with display = %q", st)
	}
	// The read endpoint's JSON shape decodes into it.
	var d splitSnap
	if err := json.Unmarshal([]byte(`{"world":"s2_world","group":"vipplus","display":{"world":"Celestia","rank":"Nebula"}}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.Display.World != "Celestia" || d.Display.Rank != "Nebula" {
		t.Errorf("decoded display = %+v", d.Display)
	}
}

// The crowd line: slots when the server sends them, nothing on an empty server.
func TestSplitcraftOnline(t *testing.T) {
	var s splitSnap
	if got := splitcraftOnline(s); got != "" {
		t.Errorf("empty server = %q", got)
	}
	s.Server.Online = 12
	if got := splitcraftOnline(s); got != "12 online" {
		t.Errorf("no max = %q", got)
	}
	s.Server.Max = 50
	if got := splitcraftOnline(s); got != "12/50 online" {
		t.Errorf("with max = %q", got)
	}
	appSplitcraft = "123"
	defer func() { appSplitcraft = "" }()
	if a := splitcraftActivity(s, ""); a.State != "on Java · 12/50 online" {
		t.Errorf("state = %q", a.State)
	}
}

// glow's versioned logo URL wins for the corner image, so a new picture beats
// Discord's URL cache; without it the built-in URL stays.
func TestSplitcraftLogoFromDisplay(t *testing.T) {
	s := splitSnap{Name: "Melocet"}
	if a := splitcraftActivity(s, ""); a.Assets.SmallImage != splitcraftImage {
		t.Errorf("built-in corner = %q", a.Assets.SmallImage)
	}
	s.Display.Logo = "https://glow.moe/games/splitcraft.png?v=2"
	if a := splitcraftActivity(s, ""); a.Assets.SmallImage != s.Display.Logo || a.Assets.LargeImage == s.Display.Logo {
		t.Errorf("display logo: large=%q small=%q", a.Assets.LargeImage, a.Assets.SmallImage)
	}
	// No skin to show (Bedrock without a uuid): the logo becomes the big picture.
	b := splitSnap{Name: ".Steve", Platform: "bedrock"}
	b.Display.Logo = s.Display.Logo
	if a := splitcraftActivity(b, ""); a.Assets.LargeImage != b.Display.Logo || a.Assets.SmallImage != glowIcon {
		t.Errorf("bedrock: large=%q small=%q", a.Assets.LargeImage, a.Assets.SmallImage)
	}
	// Anything but https is ignored.
	s.Display.Logo = "http://evil.example/x.png"
	if a := splitcraftActivity(s, ""); a.Assets.SmallImage != splitcraftImage {
		t.Errorf("non-https logo used: %q", a.Assets.SmallImage)
	}
}
