// Package orchestrator unifies the League + Forza collectors behind one poll
// loop and a single Status the GUI can render. Forza wins while its Data Out
// telemetry is flowing (you're driving, not in a LoL game); otherwise it polls
// the League live API. Mirrors the console app's auto-detect, minus the CLI.
package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
	"github.com/glow-moe/glow-collector/internal/clips"
	"github.com/glow-moe/glow-collector/internal/config"
	"github.com/glow-moe/glow-collector/internal/cs2"
	"github.com/glow-moe/glow-collector/internal/ddragon"
	"github.com/glow-moe/glow-collector/internal/discord"
	"github.com/glow-moe/glow-collector/internal/dota"
	"github.com/glow-moe/glow-collector/internal/fortnite"
	"github.com/glow-moe/glow-collector/internal/forza"
	"github.com/glow-moe/glow-collector/internal/lcu"
	"github.com/glow-moe/glow-collector/internal/live"
	"github.com/glow-moe/glow-collector/internal/pair"
	"github.com/glow-moe/glow-collector/internal/poster"
	"github.com/glow-moe/glow-collector/internal/proc"
	"github.com/glow-moe/glow-collector/internal/roblox"
	"github.com/glow-moe/glow-collector/internal/snapshot"
	"github.com/glow-moe/glow-collector/internal/steam"
	"github.com/glow-moe/glow-collector/internal/tft"
	"github.com/glow-moe/glow-collector/internal/valorant"
)

// liveSettings mirrors the L!VE preferences the user sets on the site (the
// dashboard's L!VE tab). The collector reads them from /api/live/settings so the
// GUI never needs its own copy - the site is the single source of truth.
type liveSettings struct {
	// Sv names this version of the member's own settings; a push answer with a
	// different one means they changed on glow.moe. RefreshSec is how often to
	// read them anyway, QuietSec how often a frame goes out with nobody watching.
	Sv             string `json:"sv"`
	RefreshSec     int    `json:"refreshSec"`
	QuietSec       int    `json:"quietSec"`
	HideEnemyNames bool   `json:"hideEnemyNames"`
	HideMyName     bool   `json:"hideMyName"`
	DelaySec       int    `json:"delaySec"`
	// The OBS overlay's look (accent + which blocks show + render scale). The
	// self-contained /overlay page reads these from /live.json so changing them in
	// the dashboard themes the overlay on the next refresh - no URL to re-copy.
	OverlayAccent string      `json:"overlayAccent"`
	OverlayScale  float64     `json:"overlayScale"`
	OverlayShow   overlayShow `json:"overlayShow"`
	// LcuReads are the League client paths glow.moe wants read raw (lcu.ReadRaw
	// keeps them to its read-only allowlist).
	LcuReads []lcuRead `json:"lcuReads"`
	// Presence re-words the Discord status per kind (presence_tpl.go).
	Presence map[string]presenceTpl `json:"presence"`
	// LolNames name League queues, modes and maps ahead of the app's tables.
	LolNames *struct {
		Queues map[string]string `json:"queues"`
		Modes  map[string]string `json:"modes"`
		Maps   map[string]string `json:"maps"`
	} `json:"lolNames"`
	// ValorantNames name maps and modes for the Discord status; ValorantPick
	// trims the presence blob sent to the site (empty = all of it).
	ValorantNames *valorantNames `json:"valorantNames"`
	ValorantPick  []string       `json:"valorantPick"`
	// ValorantMatch turns on the match reads (valorant/remote.go): who's in
	// agent select and the match, the server, the scoreboard after.
	ValorantMatch bool `json:"valorantMatch"`
	// Fortnite turns on the Fortnite reader (internal/fortnite).
	Fortnite bool `json:"fortnite"`
	// DiscordApps swaps the Discord application a status kind runs under
	// ("valorant", "lol-lobby", ...), e.g. when a game gets its own.
	DiscordApps map[string]string `json:"discordApps"`
	// DotaNames name Dota heroes whose internal key doesn't ("queenofpain").
	DotaNames map[string]string `json:"dotaNames"`
	// CS2 turns on Counter-Strike 2's game state (internal/cs2): the app writes
	// its cfg and listens only while this is on.
	CS2 bool `json:"cs2"`
	// PcGames are games spotted by their exe when Steam doesn't know them
	// (exe, lowercase -> name); empty = off.
	PcGames map[string]string `json:"pcGames"`
	// FallbackBase is a glow.moe address that skips Cloudflare, tried when
	// glow.moe can't be reached (poster/fallback.go).
	FallbackBase string `json:"fallbackBase"`
	// Clips offers the clip buffer to this account (internal/clips). The
	// member still turns it on in the app.
	Clips bool `json:"clips"`
	// What of clips glow.moe opened for this account (one switch each, no new
	// build needed): GG and counts, the Discord webhook, F9 screenshots.
	ClipsReactions bool `json:"clipsReactions"`
	ClipsWebhook   bool `json:"clipsWebhook"`
	ClipsShots     bool `json:"clipsShots"`
	// ClipsPause: glow.moe stopped recording for everyone for now (something
	// about clips broke), with its line for the Clips window.
	ClipsPause struct {
		Recording bool   `json:"recording"`
		Note      string `json:"note"`
	} `json:"clipsPause"`
}

// lcuRead is one raw client read: send it under Key, re-read every Every
// seconds. Each "member" reads Path once per lobby member with {puuid} filled
// in and sends a list in member order (null where a read failed). {me} is your
// own puuid. Pick keeps only those top-level fields of each body. Phases, when
// set, limits the read to those gameflow phases ("None" = in the client).
type lcuRead struct {
	Key    string   `json:"key"`
	Path   string   `json:"path"`
	Every  int      `json:"every"`
	Each   string   `json:"each"`
	Pick   []string `json:"pick"`
	Phases []string `json:"phases"`
}

type rawEntry struct {
	at   time.Time // last attempt
	good time.Time // last good read
	data json.RawMessage
}

var (
	rawKeyRE   = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	rawFieldRE = regexp.MustCompile(`^[A-Za-z0-9_.]{1,96}$`)
	puuidRE    = regexp.MustCompile(`^[a-z0-9-]{8,100}$`)
)

// rawRead returns one cached raw body, re-reading it when its interval is up;
// a failed read keeps the last good body.
func (o *Orchestrator) rawRead(leaguePath, cacheKey, path string, every time.Duration, pick []string) (json.RawMessage, bool) {
	o.mu.Lock()
	e, ok := o.rawCache[cacheKey]
	o.mu.Unlock()
	if !ok || time.Since(e.at) >= every {
		if b, err := lcu.ReadRaw(leaguePath, path); err == nil {
			e = rawEntry{at: time.Now(), good: time.Now(), data: lcu.PickFields(b, pick)}
			ok = true
		} else if ok && time.Since(e.good) < 2*every {
			e.at = time.Now() // a blip: keep the last good body, try again next interval
		} else {
			ok = false // gone (left champ select...): drop it, never send stale state
			o.mu.Lock()
			delete(o.rawCache, cacheKey)
			o.mu.Unlock()
		}
		if ok {
			o.mu.Lock()
			if o.rawCache == nil {
				o.rawCache = map[string]rawEntry{}
			}
			o.rawCache[cacheKey] = e
			o.mu.Unlock()
		}
	}
	return e.data, ok && len(e.data) > 0
}

// lcuRaw returns the site's raw client reads (at most 16, each member read for
// at most 10 members). puuids are the lobby members in snapshot order.
func (o *Orchestrator) lcuRaw(leaguePath string, reads []lcuRead, phase, self string, puuids []string) map[string]json.RawMessage {
	if len(reads) == 0 {
		return nil
	}
	o.mu.Lock()
	if len(o.rawCache) > 64 { // players from old lobbies
		for k, e := range o.rawCache {
			if time.Since(e.at) > 10*time.Minute {
				delete(o.rawCache, k)
			}
		}
	}
	o.mu.Unlock()
	out := map[string]json.RawMessage{}
	for i, r := range reads {
		if i >= 16 || !rawKeyRE.MatchString(r.Key) || !inPhase(r.Phases, phase) {
			continue
		}
		path := r.Path
		if strings.Contains(path, "{me}") {
			if !puuidRE.MatchString(self) {
				continue
			}
			path = strings.Replace(path, "{me}", self, 1)
		}
		every := time.Duration(r.Every) * time.Second
		if every < 2*time.Second {
			every = 2 * time.Second
		}
		pick := make([]string, 0, len(r.Pick))
		for _, f := range r.Pick {
			if rawFieldRE.MatchString(f) && len(pick) < 64 {
				pick = append(pick, f)
			}
		}
		if r.Each == "member" {
			if strings.Count(path, "{puuid}") != 1 || len(puuids) == 0 {
				continue
			}
			list := make([]json.RawMessage, 0, len(puuids))
			got := false
			for j, p := range puuids {
				body := json.RawMessage("null")
				one := strings.Replace(path, "{puuid}", p, 1)
				if j < 10 && puuidRE.MatchString(p) && lcu.RawAllowed(one) {
					if b, ok := o.rawRead(leaguePath, r.Key+"|"+p, one, every, pick); ok {
						body, got = b, true
					}
				}
				list = append(list, body)
			}
			if b, err := json.Marshal(list); err == nil && got {
				out[r.Key] = b
			}
			continue
		}
		if !lcu.RawAllowed(path) {
			continue
		}
		if b, ok := o.rawRead(leaguePath, r.Key, path, every, pick); ok {
			out[r.Key] = b
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// inPhase: no phase list means every phase; "None" also covers an empty phase.
func inPhase(phases []string, phase string) bool {
	if len(phases) == 0 {
		return true
	}
	if phase == "" {
		phase = "None"
	}
	for _, p := range phases {
		if p == phase {
			return true
		}
	}
	return false
}

// memberPuuids lists the lobby members' puuids in snapshot order.
func memberPuuids(l *lcu.Lobby) []string {
	out := make([]string, len(l.Members))
	for i, m := range l.Members {
		out[i] = m.Puuid
	}
	return out
}

// overlayShow mirrors OverlayShow on the site: which blocks the in-game card
// shows and whether it's the full card or the compact rank + KDA strip.
type overlayShow struct {
	Stats  bool   `json:"stats"`
	Spells bool   `json:"spells"`
	Runes  bool   `json:"runes"`
	Mode   string `json:"mode"`
}

// fetchSettings reads the member's L!VE settings. err is poster.ErrUnlinked
// when glow.moe turns the key down (401), so an app that isn't pushing (no
// game open) still finds out its PC was unlinked.
// withShows is s with the app's own "What shows up" copy over it: the keys
// the app itself applies (name masking, the stream delay).
func withShows(s liveSettings, shows map[string]any) liveSettings {
	if b, ok := shows["hideEnemyNames"].(bool); ok {
		s.HideEnemyNames = b
	}
	if b, ok := shows["hideMyName"].(bool); ok {
		s.HideMyName = b
	}
	if f, ok := shows["delaySec"].(float64); ok && f >= 0 && f <= 600 {
		s.DelaySec = int(f)
	}
	return s
}

// errSettingsSame: the settings haven't changed since the copy the app has
// (the server answered 304 to its ETag).
var errSettingsSame = errors.New("settings unchanged")

func fetchSettings(endpoint, token, etag string) (liveSettings, string, error) {
	var s liveSettings
	req, err := http.NewRequest(http.MethodGet, pair.BaseFrom(endpoint)+"/api/live/settings", nil)
	if err != nil {
		return s, "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	// The server's release gate applies here too: without the version the read
	// looks like a pre-26.5 build and is answered 426 (26.6 and 26.6.1 did this).
	req.Header.Set("X-Glow-Live-Version", poster.Version())
	resp, err := poster.Do(&http.Client{Timeout: 6 * time.Second}, req)
	if err != nil {
		return s, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return s, "", poster.ErrUnlinked
	}
	if resp.StatusCode == http.StatusNotModified && etag != "" {
		return s, etag, errSettingsSame
	}
	if resp.StatusCode != http.StatusOK {
		return s, "", fmt.Errorf("settings returned %s", resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		return s, "", err
	}
	poster.SetFallback(s.FallbackBase)
	if s.DotaNames != nil {
		setDotaNames(s.DotaNames)
	}
	if s.LolNames != nil {
		lcu.SetNames(s.LolNames.Queues, s.LolNames.Modes, s.LolNames.Maps)
	}
	return s, resp.Header.Get("ETag"), nil
}

// settingsDue: time to read the settings again. Every RefreshSec (a minute
// on servers that don't say), or at once when a push answer named a newer
// version of them; never within 15s of the last try.
func settingsDue(s liveSettings, at, triedAt time.Time, named string, now time.Time) bool {
	if now.Sub(triedAt) <= 15*time.Second {
		return false
	}
	if named != "" && s.Sv != "" && named != s.Sv {
		return true
	}
	every := 60 * time.Second
	if s.RefreshSec >= 60 && s.RefreshSec <= 1800 {
		every = time.Duration(s.RefreshSec) * time.Second
	}
	return now.Sub(at) > every
}

// quietEvery is how often a frame goes out while nobody is watching (and how
// often an unchanged one is sent again): the site's QuietSec, 10s to 30s.
func quietEvery(s liveSettings) time.Duration {
	if s.QuietSec >= 10 && s.QuietSec <= 30 {
		return time.Duration(s.QuietSec) * time.Second
	}
	return heartbeat
}

// animeSnap is the "now watching" the browser extension pushes to glow.moe. The
// extension owns detection; we only read it back and mirror it to Discord.
type animeSnap struct {
	Title       string  `json:"title"`
	Episode     int     `json:"episode"`
	Poster      string  `json:"poster"`
	CurrentTime float64 `json:"currentTime"`
	Duration    float64 `json:"duration"`
	Paused      bool    `json:"paused"`
}

// mangaSnap is the "now reading" (manga, webtoons) from extension 1.1.
type mangaSnap struct {
	Title   string  `json:"title"`
	Chapter float64 `json:"chapter"`
	Poster  string  `json:"poster"`
	Paused  bool    `json:"paused"` // the reader stepped away
}

// musicSnap is the "now listening" from extension 1.1 (web players).
// musicOnDiscord: Spotify and YouTube Music songs stay off Discord (the site
// still shows them). Discord shows Spotify itself for anyone who linked it, and
// these two are left to their own presence.
func musicOnDiscord(service string) bool {
	return service != "spotify" && service != "ytmusic"
}

type musicSnap struct {
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	Album       string  `json:"album"`
	Artwork     string  `json:"artwork"`
	Service     string  `json:"service"`
	URL         string  `json:"url"`
	CurrentTime float64 `json:"currentTime"`
	Duration    float64 `json:"duration"`
	Paused      bool    `json:"paused"`
}

// splitSnap is this player's row in the roster the SplitCraft server plugin
// reports to glow.moe. The plugin owns detection; we only read it back.
type splitSnap struct {
	Name             string `json:"name"`
	UUID             string `json:"uuid"` // optional; newer plugins send it, it picks the skin render
	Group            string `json:"group"`
	World            string `json:"world"`
	Platform         string `json:"platform"`
	Device           string `json:"device"` // plugin 1.2.3+: java, windows, android, ios, playstation, xbox, switch, bedrock
	SessionStartedAt int64  `json:"sessionStartedAt"`
	AFK              bool   `json:"afk"` // EssentialsX /afk, when the server runs it
	Server           struct {
		Name   string `json:"name"`
		Online int    `json:"online"`
		Max    int    `json:"max"` // player slots, when the server sends them
	} `json:"server"`
	// Display is what glow.moe names the world and rank, from the
	// splitcraft.net manifest. When present it wins over the names built into
	// this app, so a rename on the server needs no app update.
	Display struct {
		World string `json:"world"`
		Rank  string `json:"rank"`
		// Logo is the SplitCraft image URL, versioned by glow.moe so a new
		// image gets past Discord's URL cache without an app update.
		Logo string `json:"logo"`
	} `json:"display"`
}

// mirrors is what the other glow sources say this profile is doing right now.
// Each ok is false when that source is idle (or the read failed).
type mirrors struct {
	anime   animeSnap
	animeOK bool
	// animeAt / musicAt: when the source's frame was taken (now minus its
	// age), so the progress bar starts from the real position, not the read.
	animeAt time.Time
	manga   mangaSnap
	mangaOK bool
	music   musicSnap
	musicOK bool
	musicAt time.Time
	split   splitSnap
	splitOK bool
}

// mirrorEvery is how often the mirrors are re-read. They move on the scale of
// an episode or a world hop, so every 10s is plenty; reading them on every
// 1.5s tick (up to 26.6.2) was about half of all the live traffic glow.moe saw.
const mirrorEvery = 10 * time.Second

// fetchMirrors reads the anime "now watching" and the SplitCraft session in
// one request (the read endpoint folds several games into a single answer).
// ok is false when the request itself failed.
func fetchMirrors(endpoint, userID string) (mirrors, bool) {
	var out struct {
		Games struct {
			Anime struct {
				Live     bool       `json:"live"`
				Snapshot *animeSnap `json:"snapshot"`
				AgeMs    int64      `json:"ageMs"`
			} `json:"anime"`
			Manga struct {
				Live     bool       `json:"live"`
				Snapshot *mangaSnap `json:"snapshot"`
			} `json:"manga"`
			Music struct {
				Live     bool       `json:"live"`
				Snapshot *musicSnap `json:"snapshot"`
				AgeMs    int64      `json:"ageMs"`
			} `json:"music"`
			Splitcraft struct {
				Live     bool       `json:"live"`
				Snapshot *splitSnap `json:"snapshot"`
			} `json:"splitcraft"`
		} `json:"games"`
	}
	// userID is a cuid ([a-z0-9]), safe to place in the query without escaping.
	u := pair.BaseFrom(endpoint) + "/api/live/read?u=" + userID + "&games=anime,manga,music,splitcraft"
	resp, err := (&http.Client{Timeout: 6 * time.Second}).Get(u)
	if err != nil {
		return mirrors{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return mirrors{}, false
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return mirrors{}, false
	}
	var m mirrors
	now := time.Now()
	if a := out.Games.Anime; a.Live && a.Snapshot != nil && a.Snapshot.Title != "" {
		m.anime, m.animeOK = *a.Snapshot, true
		m.animeAt = now.Add(-time.Duration(a.AgeMs) * time.Millisecond)
	}
	if r := out.Games.Manga; r.Live && r.Snapshot != nil && r.Snapshot.Title != "" {
		m.manga, m.mangaOK = *r.Snapshot, true
	}
	if r := out.Games.Music; r.Live && r.Snapshot != nil && r.Snapshot.Title != "" {
		m.music, m.musicOK = *r.Snapshot, true
		m.musicAt = now.Add(-time.Duration(r.AgeMs) * time.Millisecond)
	}
	if s := out.Games.Splitcraft; s.Live && s.Snapshot != nil {
		m.split, m.splitOK = *s.Snapshot, true
	}
	return m, true
}

// readMirrors hands back the cached mirrors and re-reads them once they are
// older than mirrorEvery. A failed read counts as "nothing live", the same as
// before, so a dead connection never leaves a stale presence on Discord.
func (o *Orchestrator) readMirrors(endpoint, userID string) mirrors {
	o.mu.Lock()
	fresh := !o.mirrorsAt.IsZero() && time.Since(o.mirrorsAt) < mirrorEvery
	cached := o.mirrorsCache
	o.mu.Unlock()
	if fresh {
		return cached
	}
	m, _ := fetchMirrors(endpoint, userID)
	o.mu.Lock()
	o.mirrorsAt = time.Now()
	o.mirrorsCache = m
	o.mu.Unlock()
	return m
}

// animeDetail is the one-line status the GUI shows for anime.
func animeDetail(a animeSnap) string {
	if a.Episode > 0 {
		return fmt.Sprintf("%s · Ep %d", a.Title, a.Episode)
	}
	return a.Title
}

// progressBar turns "this far into something this long, as of `at`" into the
// start/end pair Discord draws as a bar with the time left. Paused, unknown
// length or no frame time: no bar. Start is rounded to whole seconds so the
// 10s re-read doesn't jitter it into a fresh update every time.
func progressBar(pos, length float64, paused bool, at time.Time) *discord.Timestamps {
	if paused || length <= 0 || at.IsZero() || pos < 0 || pos > length {
		return nil
	}
	start := at.Add(-time.Duration(pos * float64(time.Second))).Truncate(time.Second)
	return &discord.Timestamps{Start: start.UnixMilli(), End: start.Add(time.Duration(length * float64(time.Second))).UnixMilli()}
}

func animeActivityAt(a animeSnap, username string, at time.Time) discord.Activity {
	state := ""
	if a.Episode > 0 {
		state = fmt.Sprintf("Episode %d", a.Episode)
	}
	if a.Paused {
		state = joinDots(state, "paused")
	}
	large := glowIcon
	if a.Poster != "" {
		large = a.Poster
	}
	act := discord.Activity{
		Type:    3, // Watching (so Discord reads "Watching glow.moe", not "Playing")
		Details: a.Title,
		State:   state,
		Assets: &discord.Assets{
			LargeImage: large,
			LargeText:  a.Title,
			SmallImage: glowIcon,
			SmallText:  "glow.moe",
		},
	}
	act.Timestamps = progressBar(a.CurrentTime, a.Duration, a.Paused, at)
	if username != "" {
		act.Buttons = []discord.Button{
			{Label: "Anime profile", URL: "https://glow.moe/" + username + "/anime"},
			{Label: "View my Glow profile", URL: "https://glow.moe/" + username},
		}
	}
	return act
}

// readingActivity: Discord has no "Reading" verb, so it's a plain activity
// whose first line says it. A chapter has no length, so instead of a bar it
// shows time spent on this series (from when this app first saw it).
func readingActivity(r mangaSnap, username string, since time.Time) discord.Activity {
	ch := ""
	if r.Chapter > 0 {
		ch = "Chapter " + strconv.FormatFloat(r.Chapter, 'f', -1, 64)
	}
	if r.Paused {
		ch = joinDots(ch, "away")
	}
	large := glowIcon
	if r.Poster != "" {
		large = r.Poster
	}
	act := discord.Activity{
		Details: atLeast2("Reading "+r.Title, "Reading manga"),
		State:   atLeast2(ch, ""),
		Assets:  &discord.Assets{LargeImage: large, LargeText: atLeast2(r.Title, "manga"), SmallImage: glowIcon, SmallText: "glow.moe"},
	}
	if !since.IsZero() && !r.Paused {
		act.Timestamps = &discord.Timestamps{Start: since.UnixMilli()}
	}
	if username != "" {
		act.Buttons = []discord.Button{
			{Label: "Reading page", URL: "https://glow.moe/" + username + "/manga"},
			{Label: "View my Glow profile", URL: "https://glow.moe/" + username},
		}
	}
	return act
}

// musicActivity is "Listening to …" with the song's progress bar.
func musicActivity(m musicSnap, username string, at time.Time) discord.Activity {
	large := glowIcon
	if m.Artwork != "" {
		large = m.Artwork
	}
	state := m.Artist
	if m.Paused {
		state = joinDots(state, "paused")
	}
	act := discord.Activity{
		Type:    2, // Listening
		Details: atLeast2(m.Title, "Music"),
		State:   atLeast2(state, ""),
		Assets:  &discord.Assets{LargeImage: large, LargeText: atLeast2(m.Album, m.Title), SmallImage: glowIcon, SmallText: "glow.moe"},
	}
	act.Timestamps = progressBar(m.CurrentTime, m.Duration, m.Paused, at)
	btns := []discord.Button{}
	if strings.HasPrefix(m.URL, "https://") && len(m.URL) <= 512 {
		btns = append(btns, discord.Button{Label: "Listen along", URL: m.URL})
	}
	if username != "" {
		btns = append(btns, discord.Button{Label: "View my Glow profile", URL: "https://glow.moe/" + username})
	}
	if len(btns) > 0 {
		act.Buttons = btns
	}
	return act
}

// splitcraftRanks are the store ranks by their Season 2 names (the LuckPerms
// slugs did not change when the ranks were renamed).
var splitcraftRanks = map[string]string{
	"vip": "Star", "vipplus": "Nebula", "vip+": "Nebula", "mvp": "Galaxy", "creator": "Creator",
}

// splitcraftGroup turns the plugin's LuckPerms group slug into the badge the
// server shows in chat. Unknown groups pass through as they are.
func splitcraftGroup(group string) string {
	if group == "" {
		return ""
	}
	if group == "glowplus" {
		return "Glow+"
	}
	if name, ok := splitcraftRanks[strings.ToLower(group)]; ok {
		return name
	}
	// Any other rank reads as a shouted slug (insane, hardcore ...): "plus"
	// becomes the sign, the rest goes upper case, so a rank the server adds
	// later needs no app update.
	g := strings.ToLower(group)
	plus := ""
	if strings.HasSuffix(g, "plus") {
		g, plus = strings.TrimSuffix(g, "plus"), "+"
	} else if strings.HasSuffix(g, "+") {
		g, plus = strings.TrimSuffix(g, "+"), "+"
	}
	g = strings.Trim(g, "_- ")
	if g == "" {
		return ""
	}
	if g == "glow" && plus == "+" { // glow_plus, GlowPlus, glow+ all mean the same badge
		return "Glow+"
	}
	return strings.ToUpper(g) + plus
}

// splitcraftBaseBuildRoles normalizes the side at the end of a Base Build line.
var splitcraftBaseBuildRoles = map[string]string{
	"lobby": "Lobby", "waiting": "waiting", "watching": "watching",
	"human": "Human", "zombie": "Zombie", "alpha zombie": "Alpha zombie",
}

// splitcraftBaseBuild rebuilds a Base Build presence line ("Base Build ·
// mansion · Zombie") with the map title-cased; ok is false for any other world.
func splitcraftBaseBuild(world string) (string, bool) {
	parts := strings.Split(world, "·")
	if !strings.EqualFold(strings.TrimSpace(parts[0]), "base build") {
		return "", false
	}
	out := []string{"Base Build"}
	rest := make([]string, 0, len(parts)-1)
	for _, p := range parts[1:] {
		if p = strings.TrimSpace(p); p != "" {
			rest = append(rest, p)
		}
	}
	role := ""
	if n := len(rest); n > 0 {
		if r, ok := splitcraftBaseBuildRoles[strings.ToLower(rest[n-1])]; ok {
			role, rest = r, rest[:n-1]
		}
	}
	for _, m := range rest {
		out = append(out, titleWords(m))
	}
	if role != "" {
		out = append(out, role)
	}
	return strings.Join(out, " · "), true
}

// titleWords capitalizes the first letter of every word ("sky_temple" reads
// "Sky Temple").
func titleWords(s string) string {
	words := strings.Fields(strings.ReplaceAll(s, "_", " "))
	for i, w := range words {
		r := []rune(w)
		words[i] = strings.ToUpper(string(r[0])) + string(r[1:])
	}
	return strings.Join(words, " ")
}

// splitcraftWorld names a world the way players say it: Floralia is Season 1,
// Celestia Season 2, spawn_s2 the lobby island, Base Build lines keep their
// map and side. Custom worlds keep their name.
func splitcraftWorld(world string) string {
	if line, ok := splitcraftBaseBuild(world); ok {
		return line
	}
	w := strings.ToLower(strings.TrimSpace(world))
	switch w {
	case "world", "overworld":
		return "Floralia"
	case "world_nether", "nether":
		return "Floralia · Nether"
	case "s2_world":
		return "Celestia"
	case "s2_world_nether":
		return "Celestia · Nether"
	case "spawn_s2":
		return "Lobby"
	}
	switch {
	case strings.HasSuffix(w, "_the_end") || w == "the_end" || w == "end":
		return "The End"
	case strings.HasSuffix(w, "_nether"):
		return "Nether"
	}
	return strings.ReplaceAll(world, "_", " ")
}

// splitcraftState is the second Rich Presence line: where and as what rank.
// glow's display names come first; the built-in ones cover an older glow or a
// missing manifest.
func splitcraftState(s splitSnap) string {
	state := s.Display.World
	if state == "" {
		state = splitcraftWorld(s.World)
	}
	if s.AFK {
		state = "AFK" // where they are matters less than that they stepped away
	}
	g := s.Display.Rank
	if g == "" {
		g = splitcraftGroup(s.Group)
	}
	if g != "" {
		if state != "" {
			state += " · "
		}
		state += g
	}
	return state
}

// splitcraftDevice names what they play on: the plugin's device when it sends
// one (1.2.3+), the edition otherwise.
func splitcraftDevice(s splitSnap) string {
	labels := map[string]string{
		"java": "Java", "windows": "Windows", "android": "Android", "ios": "iOS",
		"playstation": "PlayStation", "xbox": "Xbox", "switch": "Nintendo Switch", "bedrock": "Bedrock",
	}
	if l, ok := labels[strings.ToLower(s.Device)]; ok {
		return l
	}
	if l, ok := labels[strings.ToLower(s.Platform)]; ok {
		return l
	}
	return "Java"
}

// splitcraftDetail is the one-line status the GUI shows for SplitCraft.
func splitcraftDetail(s splitSnap) string {
	server := s.Server.Name
	if server == "" {
		server = "SplitCraft"
	}
	parts := []string{server}
	if st := splitcraftState(s); st != "" {
		parts = append(parts, st)
	}
	parts = append(parts, "on "+splitcraftDevice(s))
	return strings.Join(parts, " · ")
}

// plainID lowercases a Minecraft uuid and drops its dashes; "" when it is not
// a 32-hex-digit id (the value goes straight into a URL, so nothing else passes).
func plainID(uuid string) string {
	out := make([]byte, 0, 32)
	for i := 0; i < len(uuid); i++ {
		c := uuid[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
			out = append(out, c)
		case c >= 'A' && c <= 'F':
			out = append(out, c+('a'-'A'))
		case c == '-':
		default:
			return ""
		}
	}
	if len(out) != 32 {
		return ""
	}
	return string(out)
}

// isMCName reports whether n is a Java Minecraft name ([A-Za-z0-9_], 1-16).
func isMCName(n string) bool {
	if n == "" || len(n) > 16 {
		return false
	}
	for i := 0; i < len(n); i++ {
		c := n[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// splitcraftSkin is the large Rich Presence image: the player's own Minecraft
// face, served by splitcraft.net's skin endpoint (the public skin services did
// not load in Discord's image fetcher; splitcraft.net renders from Mojang and
// answers with a plain PNG). The SplitCraft mark when there is nothing to
// render (Bedrock players, or an odd name).
func splitcraftSkin(s splitSnap) string {
	// A Floodgate uuid works too: splitcraft.net resolves Bedrock skins via
	// Geyser. Without a uuid a Bedrock name (prefixed, may hold spaces) has no
	// render, so it falls through to the mark.
	if id := plainID(s.UUID); id != "" {
		return "https://splitcraft.net/api/skin/" + id + ".png?size=256"
	}
	if s.Platform != "bedrock" && isMCName(s.Name) {
		return "https://splitcraft.net/api/skin/" + s.Name + ".png?size=256"
	}
	return splitcraftLogo(s)
}

// splitcraftLogo is the SplitCraft image: the versioned URL glow.moe sends when
// it does, the built-in one otherwise.
func splitcraftLogo(s splitSnap) string {
	if strings.HasPrefix(s.Display.Logo, "https://") && len(s.Display.Logo) <= 256 {
		return s.Display.Logo
	}
	return splitcraftImage
}

// atLeast2 keeps Discord's two-character minimum for text fields: a single
// character is replaced by the fallback (which may be empty = field omitted).
func atLeast2(s, fallback string) string {
	if len(s) == 1 {
		return fallback
	}
	return s
}

// joinDots glues the non-empty parts with the middle dot the cards use.
func joinDots(parts ...string) string {
	kept := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " · ")
}

// splitcraftOnline is the crowd line: "12/50 online" when the server sends its
// slot count, "12 online" otherwise, nothing on an empty server.
func splitcraftOnline(s splitSnap) string {
	if s.Server.Online <= 0 {
		return ""
	}
	if s.Server.Max > 0 {
		return fmt.Sprintf("%d/%d online", s.Server.Online, s.Server.Max)
	}
	return fmt.Sprintf("%d online", s.Server.Online)
}

// splitcraftActivity builds the Discord Rich Presence for a SplitCraft session.
// Under the SplitCraft Discord app the headline already reads "Playing
// SplitCraft", so the two lines carry where you are and how busy the server is;
// without that app id (shared glow app) the first line has to name the server.
func splitcraftActivity(s splitSnap, username string) discord.Activity {
	server := s.Server.Name
	if server == "" {
		server = "SplitCraft"
	}
	online := splitcraftOnline(s)
	device := "on " + splitcraftDevice(s)
	// Dedicated app: "Playing SplitCraft" is the headline, so line one is where
	// and as what, line two is the device and the crowd. Shared glow app: line
	// one has to name the server, the rest folds into line two.
	details, state := splitcraftState(s), joinDots(device, online)
	if appSplitcraft == "" {
		details, state = "Playing on "+server, joinDots(splitcraftState(s), device)
	}
	skin, logo := splitcraftSkin(s), splitcraftLogo(s)
	assets := &discord.Assets{LargeImage: skin, LargeText: server, SmallImage: glowIcon, SmallText: "glow.moe"}
	if skin != logo {
		// The big picture is the player, so the corner carries the server mark.
		assets.LargeText = atLeast2(s.Name, server)
		assets.SmallImage, assets.SmallText = logo, server
	}
	// Discord drops the whole activity when a text field is a single character
	// (a one-letter world name, a two-letter legacy name is fine).
	act := discord.Activity{Details: atLeast2(details, "Playing on "+server), State: atLeast2(state, ""), Assets: assets}
	if s.SessionStartedAt > 0 {
		start := s.SessionStartedAt
		if start < 1_000_000_000_000 { // seconds, not milliseconds
			start *= 1000
		}
		act.Timestamps = &discord.Timestamps{Start: start}
	}
	// Like the other games, the first button opens the live view of this game
	// (glow.moe/<you>/splitcraft), not the profile.
	if username != "" {
		act.Buttons = append(act.Buttons, discord.Button{Label: "Watch me live on Glow", URL: "https://glow.moe/" + username + "/splitcraft"})
	}
	act.Buttons = append(act.Buttons, discord.Button{Label: "Visit SplitCraft", URL: "https://splitcraft.net"})
	return act
}

// Per-game Discord apps. Each is named after the game, so the "Playing X" line
// (which Discord ties to the app name, not the activity) shows the real game.
// The ids are injected at build time (see build-*.sh + the .appids file) so they
// stay out of source control; unset means that game just skips Rich Presence.
var (
	appGlow       = ""
	appLoL        = ""
	appForzaH6    = ""
	appForzaH5    = ""
	appSplitcraft = "" // named "SplitCraft", so Discord reads "Playing SplitCraft"
	// Roblox's own public Discord application ("ROBLOX", from Discord's
	// detectable games list), so the headline reads "Playing ROBLOX". Public,
	// not a secret, so it lives here rather than in the release secrets.
	appRoblox = "363445589247131668"
)

func orGlow(id string) string {
	if id == "" {
		return appGlow
	}
	return id
}

func forzaAppID(gameID string) string {
	if gameID == "fh5" {
		return orGlow(appForzaH5)
	}
	return orGlow(appForzaH6)
}

// glowIcon is the glow badge (used as the small corner image on game presences).
const glowIcon = "https://glow.moe/icon-512.png"

// forzaImage is the large Rich Presence image while driving Forza.
const forzaImage = "https://glow.moe/games/forza.png"

// splitcraftImage is the large Rich Presence image while on SplitCraft.
const splitcraftImage = "https://glow.moe/games/splitcraft.png"

// Status is what the GUI renders each poll.
type Status struct {
	Game     string `json:"game"`     // "" | "league" | "forza"
	InGame   bool   `json:"inGame"`   // a game is being read
	Detail   string `json:"detail"`   // e.g. "Ahri · 12:34" or "Forza · 240 mph"
	Pushing  bool   `json:"pushing"`  // last tick pushed to glow.moe
	Pushes   int    `json:"pushes"`   // total pushes this session
	Err      string `json:"err"`      // last error ("" when fine)
	Delay    int    `json:"delay"`    // applied stream delay (from the site), seconds
	AppID    int    `json:"appId"`    // Steam appid of the current game (0 if none)
	GameName string `json:"gameName"` // Steam game name, for the settings list
	Hidden   bool   `json:"hidden"`   // the user turned this game off in the app
	// Target is how clips find this game's window (this PC only).
	Target proc.Target `json:"-"`
	// Tray + status line: when the last push landed (unix ms, 0 = never this
	// session) and whether the server turned this build away (426), which only
	// a successful push after an update clears.
	LastPushAt int64 `json:"lastPushAt"`
	Outdated   bool  `json:"outdated"`
	// Which game readers this build has. League is Windows-only: the Riot
	// client APIs don't work under Wine, so the Linux build never looks for it
	// and the UI hides the chip.
	League bool `json:"league"`
	// Hide on Discord: on, and until when (unix ms; 0 while on means "until
	// this game ends").
	DiscordHidden      bool  `json:"discordHidden"`
	ProfileHidden      bool  `json:"profileHidden"`
	ProfileHiddenUntil int64 `json:"profileHiddenUntil,omitempty"`
	DiscordHiddenUntil int64 `json:"discordHiddenUntil"`
}

// delayed is a snapshot waiting out the stream-snipe delay.
type delayed struct {
	at   time.Time
	snap any
}

type forzaState struct {
	mu   sync.Mutex
	snap *forza.Snapshot
	at   time.Time
}

func (f *forzaState) set(s *forza.Snapshot) {
	f.mu.Lock()
	f.snap, f.at = s, time.Now()
	f.mu.Unlock()
}

func (f *forzaState) get() (*forza.Snapshot, time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap, f.at
}

// Orchestrator runs the detect/push loop. Safe for the GUI to Start/Stop.
type Orchestrator struct {
	mu          sync.Mutex
	cfg         config.Config
	forzaGame   string
	forzaPort   int
	cancel      context.CancelFunc
	running     bool
	status      Status
	pushes      int
	overlayJSON []byte // latest masked League snapshot ({live,snapshot}) for the localhost overlay
	forza       *forzaState
	onSeenGame  func(appID int, name string) // records a Steam game for the settings list

	// Discord Rich Presence (best-effort; nil when Discord isn't running).
	dc    *discord.Client
	dcApp string // app id the current client is connected with
	// Last failed connect and its message: a closed Discord is probed at most
	// every 5s instead of on every tick.
	dcFailAt  time.Time
	dcFailErr string
	errDetail string // the raw error behind a friendlier Status.Err, for the report
	// onUnlinked runs when glow.moe turns this PC's key down (the GUI clears
	// the link and shows the link screen again), with the key it turned down.
	onUnlinked func(token string)
	username   string
	userID     string // profile cuid, for reading own anime "now watching"
	// readingTitle / readingStart: the series on Discord and since when.
	readingTitle string
	readingStart time.Time
	// The mirrors (anime, SplitCraft) as last read from glow.moe, and when.
	mirrorsCache mirrors
	rawCache     map[string]rawEntry
	pushGate     pushGate
	valLast      *valorant.State
	valAt        time.Time
	// The VALORANT stage on screen and when it started, for the Discord clock.
	valStage            string
	valStageAt          time.Time
	valMatch            valorant.Tracker
	dotaRecv            *dota.Receiver
	dotaTriedAt         time.Time
	dotaSince           time.Time // when this Dota session was first seen running (tick goroutine only)
	dotaSeenAt          time.Time
	cs2Recv             *cs2.Receiver
	cs2TriedAt          time.Time
	cs2Last             cs2.Summary             // the member's own numbers, kept while they spectate (tick goroutine only)
	cs2SeenAt, cs2Since time.Time               // CS2 open per Steam, for the restart hint
	flash               momentFlash             // a big play on the Discord status (moments.go)
	flashSeen           map[string]time.Time    // moments already flashed, by key
	dotaRun             dotaChain               // the member's kills in a row (moments.go)
	achievements        steam.AchievementWatch  // the Steam game's unlocks, for clips (moments.go)
	onStatus            func(Status)            // every status set (clips follow the game)
	match               clips.MatchInfo         // the match on now (match.go)
	onMoment            func(string)            // each big play, once (clips save it)
	onMomentAt          func(string, time.Time) // the same, told about late (fortniteKills)
	fnRun               fortniteChain           // Fortnite eliminations close together
	valR                valRounds               // VALORANT's rounds, for round clips (valorant_rounds.go)
	onRound             func(string, int)
	onRounds            func(string, map[int]string)
	pcScanAt            time.Time // last process list read for PcGames (tick goroutine only)
	pcFound             string
	pcExe               string // its exe ("" for Java Minecraft, known by its window)
	// The full-screen fallback (fullscreen.go), tick goroutine only.
	fsScanAt     time.Time
	fsPID        uint32
	fsExe        string
	fsName       string
	fsSeenPID    uint32
	fsSeenAt     time.Time
	mirrorsAt    time.Time
	steamID      uint32 // Steam account id signed in on this machine (0 = none)
	steamIDAt    time.Time
	steamSnap    steam.Snap // last good Steam answer
	steamSnapAt  time.Time  // when that answer arrived
	steamPollAt  time.Time  // when the endpoint was last asked
	steamForced  int        // appid the poll interval was last skipped for
	steamLocalID int        // what the machine reported last tick, for quit detection
	steamGameID  int        // appid the current session is for
	steamGameAt  time.Time  // when that game first appeared
	startMs      int64
	lastPresence time.Time
	presenceOn   bool
	lastPushAt   time.Time
	outdated     bool
	// Stream-snipe delay: snapshots wait here and go out delaySec later, so the
	// public live page runs behind the stream. The local OBS overlay is not
	// delayed (it is part of the stream itself).
	delayQ []delayed

	// L!VE preferences read from the site (refreshed periodically).
	settings   liveSettings
	settingsAt time.Time
	// settingsTriedAt is the last read attempt, so a failing read (server down,
	// 426, timeout) retries every 15s instead of on every tick.
	settingsTriedAt time.Time
	// settingsTag is the ETag of the settings the app has, sent back so an
	// unchanged read costs the server (and the line) almost nothing.
	settingsTag string
	// Last successful out-of-game (client) read, so a transient LCU hiccup keeps
	// the overlay + status instead of blanking them for a tick.
	lobbyAt    time.Time
	lobbyLabel string
	// Hide on Discord (tray menu): until a moment, or until the game it was
	// turned on in ends. The profile keeps updating; only Discord goes quiet.
	dcHideUntil time.Time
	// profHideUntil keeps the game off glow.moe (not Discord) until then.
	profHideUntil time.Time
	dcHideGame    string
	// Error reports to glow.moe: the kind the failing step set (push), when
	// each message was last sent (one per hour each) and the recent sends (a
	// hard cap per hour, so a broken machine cannot flood the site).
	errKind    string
	reportedAt map[string]time.Time
	reportLog  []time.Time
}

// New builds an orchestrator from the saved config.
func New(cfg config.Config) *Orchestrator {
	// Keep the Steam->Discord app-id table fresh from glow.moe (weekly), so the
	// "Playing <game>" headline covers newly released games without an app
	// update. glow.moe is reachable even where discord.com is blocked.
	go steam.RefreshLoop(pair.BaseFrom(cfg.Endpoint))
	return &Orchestrator{cfg: cfg, forzaGame: "fh6", forzaPort: 5300, forza: &forzaState{}}
}

// OnSeenGame registers the callback that records a Steam game into the local
// settings list (so the user can toggle it later). Fired once per new appid.
func (o *Orchestrator) OnSeenGame(fn func(appID int, name string)) { o.onSeenGame = fn }

// gameHidden reports whether the user turned this appid off in the app. Reads
// the live config, kept fresh by SetConfig on every save.
func (o *Orchestrator) gameHidden(appID int) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, id := range o.cfg.HiddenGames {
		if id == appID {
			return true
		}
	}
	return false
}

// SetUsername sets the profile name used for the Rich Presence button.
func (o *Orchestrator) SetUsername(name string) {
	o.mu.Lock()
	o.username = name
	o.mu.Unlock()
}

// SetUserID sets the profile id used to read the anime "now watching" back.
func (o *Orchestrator) SetUserID(id string) {
	o.mu.Lock()
	if id != o.userID {
		// Another account: whatever the mirrors said about the old one must not
		// show for the new one during the rest of the read window.
		o.mirrorsCache = mirrors{}
		o.mirrorsAt = time.Time{}
	}
	o.userID = id
	o.mu.Unlock()
}

// SetConfig swaps the config the loop reads (token/delay changes take effect
// next tick; poll interval applies on the next Start).
// OnUnlinked registers what happens when glow.moe turns this PC's key down.
func (o *Orchestrator) OnUnlinked(fn func(token string)) {
	o.mu.Lock()
	o.onUnlinked = fn
	o.mu.Unlock()
}

// unlinked hands the turned-down key to OnUnlinked's func, off the tick (it
// stops the orchestrator, which waits for the tick).
func (o *Orchestrator) unlinked(token string) {
	o.mu.Lock()
	fn := o.onUnlinked
	o.mu.Unlock()
	if fn != nil {
		go fn(token)
	}
}

func (o *Orchestrator) SetConfig(cfg config.Config) {
	o.mu.Lock()
	o.cfg = cfg
	o.mu.Unlock()
}

// Status returns the latest status snapshot.
func (o *Orchestrator) Status() Status {
	o.mu.Lock()
	defer o.mu.Unlock()
	s := o.status
	s.DiscordHidden = o.discordHiddenLocked(time.Now())
	if s.ProfileHidden = o.profileHiddenLocked(time.Now()); s.ProfileHidden {
		s.ProfileHiddenUntil = o.profHideUntil.UnixMilli()
	}
	if s.DiscordHidden && !o.dcHideUntil.IsZero() {
		s.DiscordHiddenUntil = o.dcHideUntil.UnixMilli()
	}
	return s
}

// HideOnProfile keeps what's being played off glow.moe for d: nothing is
// pushed, so the profile drops the live game within its 15s window. Discord
// carries on (that has its own hide).
func (o *Orchestrator) HideOnProfile(d time.Duration) {
	o.mu.Lock()
	o.profHideUntil = time.Now().Add(d)
	o.mu.Unlock()
}

// ShowOnProfile ends a profile hide early.
func (o *Orchestrator) ShowOnProfile() {
	o.mu.Lock()
	o.profHideUntil = time.Time{}
	o.mu.Unlock()
}

func (o *Orchestrator) profileHiddenLocked(now time.Time) bool {
	if o.profHideUntil.IsZero() {
		return false
	}
	if now.Before(o.profHideUntil) {
		return true
	}
	o.profHideUntil = time.Time{}
	return false
}

// HideOnDiscord takes the Rich Presence down for d. glow.moe keeps getting
// the game; only Discord stops showing it.
func (o *Orchestrator) HideOnDiscord(d time.Duration) {
	o.mu.Lock()
	o.dcHideUntil, o.dcHideGame = time.Now().Add(d), ""
	o.mu.Unlock()
	o.clearPresence()
}

// HideOnDiscordForGame hides the Rich Presence until the game running now
// ends; false (and nothing changes) when no game is on.
func (o *Orchestrator) HideOnDiscordForGame() bool {
	o.mu.Lock()
	if !o.status.InGame || o.status.Game == "" {
		o.mu.Unlock()
		return false
	}
	o.dcHideGame, o.dcHideUntil = o.status.Game, time.Time{}
	o.mu.Unlock()
	o.clearPresence()
	return true
}

// ShowOnDiscord ends a hide early; the next tick publishes again.
func (o *Orchestrator) ShowOnDiscord() {
	o.mu.Lock()
	o.dcHideUntil, o.dcHideGame = time.Time{}, ""
	o.lastPresence = time.Time{} // skip the 5s throttle so it comes back at once
	o.mu.Unlock()
}

// discordHiddenLocked reports whether Discord is hidden right now, dropping a
// hide whose time ran out or whose game ended. Call with o.mu held.
func (o *Orchestrator) discordHiddenLocked(now time.Time) bool {
	if o.dcHideGame != "" {
		if o.status.InGame && o.status.Game == o.dcHideGame {
			return true
		}
		o.dcHideGame = ""
		return false
	}
	if !o.dcHideUntil.IsZero() {
		if now.Before(o.dcHideUntil) {
			return true
		}
		o.dcHideUntil = time.Time{}
	}
	return false
}

// Running reports whether the loop is active.
// DiscordState says whether a Discord client is connected and, when not, the
// last connect error ("Discord not running").
func (o *Orchestrator) DiscordState() (bool, string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.dc != nil, o.dcFailErr
}

func (o *Orchestrator) Running() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.running
}

// Start begins the Forza listener + poll loop (no-op if already running).
func (o *Orchestrator) Start() {
	o.mu.Lock()
	if o.running {
		o.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	o.cancel = cancel
	o.running = true
	o.startMs = time.Now().UnixMilli()
	o.pushes = 0
	o.mu.Unlock()

	// Discord connects lazily per game (see presence → useApp), so the app id
	// matches whatever you're playing.

	go o.forzaListen(ctx)
	go o.loop(ctx)
}

// Stop cancels the loop and clears the status.
func (o *Orchestrator) Stop() {
	o.mu.Lock()
	if o.cancel != nil {
		o.cancel()
	}
	o.running = false
	o.status = Status{}
	dc := o.dc
	o.dc = nil
	o.dcApp = ""
	o.presenceOn = false
	o.mu.Unlock()
	if dc != nil {
		_ = dc.Clear()
		_ = dc.Close()
	}
	o.emit(Status{})
}

// forzaListen binds Data Out (UDP) and feeds parsed packets to the shared state.
// Best-effort: silently skips Forza if the port is taken.
//
// Loopback only: the dashboard tells players to point Data Out at 127.0.0.1
// (game and app on the same PC), and a listener on 0.0.0.0 is exactly what
// makes Windows Defender Firewall pop its "blocked some features" alert on
// first launch. Binding 127.0.0.1 keeps that setup working with no prompt.
func (o *Orchestrator) forzaListen(ctx context.Context) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: o.forzaPort})
	if err != nil {
		return
	}
	defer conn.Close()
	buf := make([]byte, 2048)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		if n, _, rerr := conn.ReadFromUDP(buf); rerr == nil {
			if s, ok := forza.Parse(buf[:n], o.forzaGame); ok {
				o.forza.set(s)
			}
		}
	}
}

func (o *Orchestrator) loop(ctx context.Context) {
	o.mu.Lock()
	interval := time.Duration(o.cfg.PollMs) * time.Millisecond
	o.mu.Unlock()
	if interval < 500*time.Millisecond {
		interval = 1500 * time.Millisecond
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	o.tick()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			o.tick()
		}
	}
}

func (o *Orchestrator) tick() {
	o.mu.Lock()
	cfg := o.cfg
	uname := o.username
	start := o.startMs
	uid := o.userID
	settings := o.settings
	stale := settingsDue(settings, o.settingsAt, o.settingsTriedAt, poster.SettingsVersion(), time.Now())
	etag := o.settingsTag
	o.match = clips.MatchInfo{}
	o.mu.Unlock()

	// Pull the site's L!VE settings (delay + name masking) periodically, so what
	// the user sets on glow.moe → L!VE is exactly what the collector applies.
	if cfg.Token != "" && stale {
		o.mu.Lock()
		o.settingsTriedAt = time.Now()
		o.mu.Unlock()
		s, tag, err := fetchSettings(cfg.Endpoint, cfg.Token, etag)
		if err == nil {
			o.mu.Lock()
			o.settings = s
			o.settingsAt = time.Now()
			o.settingsTag = tag
			o.mu.Unlock()
			settings = s
		} else if errors.Is(err, errSettingsSame) {
			o.mu.Lock()
			o.settingsAt = time.Now()
			o.mu.Unlock()
		} else if errors.Is(err, poster.ErrUnlinked) {
			o.unlinked(cfg.Token)
			return
		}
	}
	// What shows up is the app's own copy now (27.1): it wins over glow's.
	settings = withShows(settings, cfg.Shows)
	effDelay := settings.DelaySec
	if effDelay == 0 {
		effDelay = cfg.DelaySec // local fallback when the site delay is 0
	}

	// The local overlay is League-only: if no League branch below populates it
	// this tick, mark it not-live at the END of the tick. Clearing up front left a
	// gap between the reset and the (slow, ~8 LCU calls) re-populate in which OBS
	// could poll an empty feed and drop the card for a beat.
	leagueOverlay := false
	defer func() {
		if !leagueOverlay {
			o.clearOverlay()
		}
	}()
	o.steamAchievements(time.Now())

	// Forza wins while telemetry is fresh (you're driving).
	if fs, at := o.forza.get(); fs != nil && time.Since(at) < 10*time.Second {
		fs.UpdatedAt = time.Now().UnixMilli()
		st := Status{Game: "forza", InGame: true, Detail: forzaDetail(fs), Pushes: o.pushes, Delay: effDelay}
		o.push(cfg, effDelay, fs, &st)
		o.presence(o.appFor("forza", forzaAppID(o.forzaGame)), o.styled("forza", forzaActivity(fs, o.forzaGame, uname, start), forzaVars(fs, o.forzaGame)))
		o.set(st)
		return
	}

	// Dota 2: the game's GSI frames, while you play a match (not in menus or
	// spectating). Same Steam switches as any Steam game: off with Steam
	// presence, or when Dota is hidden in the app's game list.
	if cfg.SteamPresence && !o.gameHidden(dota.AppID) {
		if frame, ok := o.ensureDota().Latest(15 * time.Second); ok {
			sum := dota.Summarize(frame)
			o.dotaWin(sum, time.Now())
			if sum.Playing {
				o.dotaGodlike(sum, time.Now())
				o.dotaMulti(sum, time.Now())
				st := Status{Game: "dota2", InGame: true, Detail: dotaDetail(sum), AppID: dota.AppID, GameName: "Dota 2", Pushes: o.pushes, Delay: effDelay}
				o.push(cfg, effDelay, dotaPush{Game: "dota2", Live: true, UpdatedAt: time.Now().UnixMilli(), Raw: frame}, &st)
				app, named := steamApp(dota.AppID)
				o.presence(o.appFor("dota", app), o.styled("dota", dotaActivity(sum, uname, named), dotaVars(sum)))
				o.set(st)
				return
			}
		}
	}

	// Counter-Strike 2: the game's GSI frames while you're on a map (warmup,
	// the match, the end screen); the menus go through Steam below. Same Steam
	// switches as Dota, and only while glow.moe has it on for this account.
	if settings.CS2 && cfg.SteamPresence && !o.gameHidden(cs2.AppID) {
		if frame, ok := o.ensureCS2().Latest(15 * time.Second); ok {
			if sum := o.cs2Own(cs2.Summarize(frame)); sum.Playing {
				st := Status{Game: "cs2", InGame: true, Detail: cs2Detail(sum), AppID: cs2.AppID, GameName: "Counter-Strike 2", Pushes: o.pushes, Delay: effDelay}
				o.push(cfg, effDelay, cs2Push{Game: "cs2", Live: true, UpdatedAt: time.Now().UnixMilli(), Raw: frame}, &st)
				app, _ := steamApp(cs2.AppID)
				o.cs2Kills(sum, time.Now())
				o.cs2Ace(sum, time.Now())
				o.cs2Win(sum, time.Now())
				o.presence(o.appFor("cs2", app), o.withFlash(o.styled("cs2", cs2Activity(sum, uname), cs2Vars(sum)), time.Now()))
				o.set(st)
				return
			}
		}
	}

	// VALORANT: your own presence from the Riot Client (menus, agent select,
	// the match). Checked before League: when League is up instead, the Riot
	// Client presence says so and this is skipped.
	if v := o.valorantState(); v != nil {
		inMatch := v.Phase == "INGAME" || v.Phase == "PREGAME"
		st := Status{Game: "valorant", InGame: inMatch, Detail: valorantDetail(v, settings.ValorantNames), GameName: "VALORANT", Pushes: o.pushes, Delay: effDelay}
		frame := valorantFrame(v, settings.ValorantPick)
		if settings.ValorantMatch {
			o.valMatch.Tick(v)
			frame.Raw.Match, frame.Raw.Final = o.valMatch.Latest()
			frame.Raw.Party = o.valMatch.LatestParty()
			// Round clips: each round put aside, the big ones kept once the
			// details say which (needs the match details, so only here).
			mapName, _ := settings.ValorantNames.mapOf(v.MapCode)
			o.valorantRounds(v, mapName, time.Now())
			o.valorantKeep(frame.Raw.Final)
		}
		o.push(cfg, effDelay, frame, &st)
		activity, vars := o.valorantStatus(v, settings.ValorantNames, uname)
		o.presence(o.appFor("valorant", orGlow(appValorant)), o.styled("valorant", activity, vars))
		o.set(st)
		return
	}

	// Teamfight Tactics: its own client (not League's), from the Riot Client
	// presence and the game's log. Menus and the end screen go too, as a frame
	// that isn't live.
	if t, ok := tft.Current(); ok {
		snap := snapshot.FromTFT(t, time.Now())
		st := Status{Game: "tft", InGame: snap.Live, Detail: tftDetail(snap.Tft, snap.Clock), GameName: "Teamfight Tactics", Pushes: o.pushes, Delay: effDelay}
		o.push(cfg, effDelay, snap, &st)
		o.presence(o.appFor("lol-tft", orGlow("")), o.styled("lol-tft", tftActivity(snap, tftSince(t), uname), tftVars(snap)))
		o.set(st)
		return
	}

	// Fortnite: from the game's own log (mode, match phase, its status line),
	// while glow.moe has it on for this account. The Discord status is a
	// "Competing in" card beside Fortnite's own (see fortniteActivity).
	if settings.Fortnite {
		if f, ok := fortnite.Current(); ok {
			st := Status{Game: "fortnite", InGame: f.InMatch, Detail: fortniteDetail(f), GameName: "Fortnite", Pushes: o.pushes, Delay: effDelay}
			o.setMatch(fortniteMatch(f))
			o.fortniteWin(f, time.Now())
			o.fortniteKills(fortnite.TakeElims(), time.Now())
			o.push(cfg, effDelay, fortnitePayload(f), &st)
			o.presence(o.appFor("fortnite", orGlow(appFortnite)), o.styled("fortnite", fortniteActivity(f, uname), fortniteVars(f)))
			o.set(st)
			return
		}
	}

	// League: in a live game. (Windows only; see leagueSupported.)
	if data, err := live.Fetch(); leagueSupported && err == nil {
		snap := snapshot.Build(data, ddragon.Version(), time.Now().UnixMilli())
		// Names are pushed raw; glow.moe masks them at read time per the user's
		// current L!VE privacy settings, so toggling takes effect immediately.
		st := Status{Game: "league", InGame: true, Detail: leagueDetail(snap.Me.ChampName, snap.Clock), Pushes: o.pushes, Delay: effDelay}
		o.push(cfg, effDelay, snap, &st)
		o.cacheOverlay(snap)
		leagueOverlay = true
		o.setMatch(leagueMatch(data, snap, time.Now()))
		// The big ones first: the fifth kill names the clip that waited for it.
		o.leaguePenta(snap, time.Now())
		o.leagueKills(data, snap, time.Now())
		o.leagueWin(data, snap, time.Now())
		o.presence(o.appFor("lol-game", orGlow(appLoL)), o.withFlash(o.styled("lol-game", leagueActivity(snap, data.GameData.GameTime, uname), leagueVars(snap)), time.Now()))
		o.set(st)
		return
	}

	// League out-of-game: the client is up but you're not in a match - lobby,
	// queue, champion select, the loading screen, post-game, or just sitting in
	// the client (which carries your rank / mastery / last-5 match results). We
	// push it exactly like the old console did, so the profile shows the same
	// out-of-game card AND mirror the state to Discord (under the LoL app, so it
	// still reads "Playing League of Legends"); the in-game HUD takes over once a
	// match loads.
	var lob *lcu.Lobby
	var lerr error
	if leagueSupported {
		lob, lerr = lcu.Fetch(cfg.LeaguePath)
	}
	if lerr == nil && lob != nil {
		snap := snapshot.FromLobby(lob, ddragon.Version(), time.Now().UnixMilli())
		st := Status{Game: "league", InGame: false, Detail: lob.Label, Pushes: o.pushes, Delay: effDelay}
		// The raw reads ride the push only, not the local overlay feed.
		pushed := snap
		pushed.Raw = o.lcuRaw(cfg.LeaguePath, settings.LcuReads, lob.Phase, lob.SelfPuuid, memberPuuids(lob))
		o.push(cfg, effDelay, pushed, &st)
		o.cacheOverlay(snap)
		leagueOverlay = true
		o.mu.Lock()
		o.lobbyAt, o.lobbyLabel = time.Now(), lob.Label
		o.mu.Unlock()
		o.presence(o.appFor("lol-lobby", orGlow(appLoL)), o.styled("lol-lobby", leagueLobbyActivity(snap.Lobby, uname), lobbyVars(snap.Lobby)))
		o.set(st)
		return
	}
	// The client is up but busy (a timed-out call, not "no client"): keep the
	// last card + status for a few ticks rather than flashing to "waiting".
	if lerr != nil && !errors.Is(lerr, lcu.ErrNoClient) {
		o.mu.Lock()
		recent, label := time.Since(o.lobbyAt) < 15*time.Second, o.lobbyLabel
		o.mu.Unlock()
		if recent {
			leagueOverlay = true
			o.set(Status{Game: "league", InGame: false, Detail: label, Pushes: o.pushes, Delay: effDelay})
			return
		}
	}

	// Steam: any other game launched through Steam. Sits below League and Forza
	// because those carry real telemetry, and above anime because a running game
	// beats a passive watch status. Steam's own Rich Presence often knows the map
	// or mode when Discord's does not, which is the whole point of reading it.
	if cfg.SteamPresence {
		if id, ok := o.steamAccount(); ok {
			if s, live := o.steamSnapshot(id); live {
				// Remember every game so the settings list can offer a toggle for
				// it later, even when it is not running. The callback dedupes.
				if o.onSeenGame != nil && s.AppID > 0 {
					o.onSeenGame(s.AppID, s.Game)
				}
				// The user can turn a game off entirely: nothing to the site, and
				// nothing to Discord. Their machine, their call - a privacy switch
				// that stays local.
				if o.gameHidden(s.AppID) {
					o.clearPresence()
					o.set(Status{Game: "steam", AppID: s.AppID, GameName: s.Game, Hidden: true, Delay: effDelay})
					return
				}
				// Dota out of a match: its own game state (GSI) knows that now,
				// while Steam's status line can say "Demo Hero: Lvl 30 ..." for
				// minutes after (Steam caches it, Dota doesn't always reset it).
				if s.AppID == dota.AppID && o.dotaInMenu() {
					s.Detail = "In the menu"
				}
				st := Status{Game: "steam", InGame: true, Detail: steamDetail(s), AppID: s.AppID, GameName: s.Game, Pushes: o.pushes, Delay: effDelay}
				if s.AppID == dota.AppID && o.dotaNeedsLaunchOption() {
					st.Detail = dotaLaunchHint
				}
				if s.AppID == cs2.AppID && settings.CS2 && o.cs2NeedsRestart() {
					st.Detail = cs2RestartHint
				}
				o.push(cfg, effDelay, o.steamSnapshotPayload(s), &st)
				app, named := steamApp(s.AppID)
				hints := steamGameHints(cfg.Endpoint, s.AppID)
				// On one of Glow's own game servers. Not with a stream delay on:
				// the map and a way in are exactly what that delay holds back.
				var glow *poster.GlowServer
				if effDelay == 0 {
					glow = poster.OnGlowServer(s.AppID, time.Now())
				}
				if glow != nil {
					st.Detail = joinDots(st.Detail, "on a Glow server")
					kind := steamAppKind(s.AppID)
					if hints.SelfRP {
						// The game keeps its own card; ours goes next to it under glow's.
						app, named, kind = orGlow(""), false, "glow-server"
					}
					act := glowServerActivity(steamActivity(s, uname, hints.Icon, named), *glow, s.Game, named)
					if err := o.presence(o.appFor(kind, app), withMapArt(o.styled("steam", act, steamVars(s, hints.Icon, named)), *glow)); err != nil {
						st.Detail = joinDots(st.Detail, err.Error())
					}
				} else if hints.SelfRP {
					// The game drives its own, richer Discord presence. Step off
					// that slot so we do not fight it; the site still gets the
					// status above.
					o.clearPresence()
				} else if err := o.presence(o.appFor(steamAppKind(s.AppID), app), o.styled("steam", steamActivity(s, uname, hints.Icon, named), steamVars(s, hints.Icon, named))); err != nil {
					// The push to glow.moe is the job here; Discord being closed
					// is a note, not a problem state.
					st.Detail = joinDots(st.Detail, err.Error())
				}
				o.set(st)
				return
			}
		}
	}

	// Roblox: read from the client's own log (which experience you joined),
	// named through Roblox's public API. Goes to the profile chip (with the
	// stream delay, like any game) and to Discord.
	if cfg.RobloxPresence {
		if g, ok := roblox.Current(); ok {
			st := Status{Game: "roblox", InGame: true, Detail: g.Name, GameName: g.Name, Pushes: o.pushes, Delay: effDelay}
			o.push(cfg, effDelay, robloxPayload(g), &st)
			if err := o.presence(o.appFor("roblox", orGlow(appRoblox)), o.styled("roblox", robloxActivity(g, uname, appRoblox != ""), robloxVars(g, appRoblox != ""))); err != nil {
				st.Detail = joinDots(st.Detail, err.Error())
			}
			o.set(st)
			return
		}
	}

	// A game outside Steam, spotted by its exe (the site's list). Only to the
	// site: Discord already shows these games by itself.
	if title, ok := o.pcGame(settings.PcGames); ok && !(title == javaMinecraft && o.onSplitcraft(cfg, uid)) {
		st := Status{Game: "pc", InGame: true, Detail: title, GameName: title, Pushes: o.pushes, Delay: effDelay}
		push := pcPayload{Game: "pc", Title: title, UpdatedAt: time.Now().UnixMilli()}
		o.push(cfg, effDelay, push, &st)
		o.clearPresence()
		o.set(st)
		return
	}

	// No game this tick: keep sending the delayed tail of the last one.
	o.drainDelayed(cfg, effDelay)

	// A game nothing above knows, filling the screen: clips and F8 only.
	// Below the SplitCraft check, which knows more about a Minecraft there.
	if name, ok := o.fullscreenGame(); ok && !o.onSplitcraft(cfg, uid) {
		o.clearPresence()
		o.set(Status{Game: "fullscreen", InGame: true, Detail: name + " · clips only", GameName: name, Pushes: o.pushes, Delay: effDelay})
		return
	}

	// No game running, so mirror what the other glow sources say you're doing
	// (the SplitCraft plugin's roster, the browser extension's "now watching")
	// to Discord. We only set the local Rich Presence here; those sources own
	// detection and the push. One read covers both, refreshed every 10s.
	if (cfg.SplitcraftPresence || cfg.AnimePresence || cfg.ReadingPresence || cfg.MusicPresence) && cfg.Token != "" && uid != "" {
		m := o.readMirrors(cfg.Endpoint, uid)
		// A mirror exists only for Discord, so Discord being closed is not a
		// problem to alarm about (the game branches ignore it too): the status
		// line says so and the app stays green.
		if cfg.SplitcraftPresence && m.splitOK {
			st := Status{Game: "splitcraft", InGame: true, Detail: splitcraftDetail(m.split), Pushes: o.pushes, Delay: effDelay}
			if err := o.presence(o.appFor("splitcraft", orGlow(appSplitcraft)), o.styled("splitcraft", splitcraftActivity(m.split, uname), splitVars(m.split))); err != nil {
				st.Detail = joinDots(st.Detail, err.Error())
			}
			o.set(st)
			return
		}
		if cfg.AnimePresence && m.animeOK {
			st := Status{Game: "anime", InGame: true, Detail: animeDetail(m.anime), Pushes: o.pushes, Delay: effDelay}
			if err := o.presence(o.appFor("anime", orGlow("")), o.styled("anime", animeActivityAt(m.anime, uname, m.animeAt), animeVars(m.anime))); err != nil {
				st.Detail = joinDots(st.Detail, err.Error())
			}
			o.set(st)
			return
		}
		// Watching beats reading beats listening, the same order glow.moe uses:
		// a song in a background tab is the soundtrack, the episode or the
		// page is the thing itself.
		if cfg.ReadingPresence && m.mangaOK {
			st := Status{Game: "manga", InGame: true, Detail: m.manga.Title, Pushes: o.pushes, Delay: effDelay}
			if err := o.presence(o.appFor("reading", orGlow("")), o.styled("reading", readingActivity(m.manga, uname, o.readingSince(m.manga.Title)), readingVars(m.manga))); err != nil {
				st.Detail = joinDots(st.Detail, err.Error())
			}
			o.set(st)
			return
		}
		if cfg.MusicPresence && m.musicOK && !m.music.Paused && musicOnDiscord(m.music.Service) {
			st := Status{Game: "music", InGame: true, Detail: joinDots(m.music.Title, m.music.Artist), Pushes: o.pushes, Delay: effDelay}
			if err := o.presence(o.appFor("music", orGlow("")), o.styled("music", musicActivity(m.music, uname, m.musicAt), musicVars(m.music))); err != nil {
				st.Detail = joinDots(st.Detail, err.Error())
			}
			o.set(st)
			return
		}
	}

	// Nothing running.
	o.clearPresence()
	o.set(Status{Detail: "Waiting for a game…", Pushes: o.pushes, Delay: effDelay})
}

func (o *Orchestrator) push(cfg config.Config, delaySec int, snap any, st *Status) {
	if cfg.Token == "" {
		st.Err = "not linked"
		return
	}
	// Nothing goes out until the site's L!VE settings have loaded once: they
	// carry the stream-snipe delay, and without them a failed first fetch would
	// publish live with no delay at all. They are retried every 15s until then.
	o.mu.Lock()
	loaded := !o.settingsAt.IsZero()
	o.mu.Unlock()
	if !loaded {
		st.Err = "waiting for your L!VE settings"
		return
	}
	// With a delay set, queue this tick's snapshot and send the one that has
	// now aged past the delay (the newest such, older ones are dropped).
	if delaySec > 0 {
		now := time.Now()
		o.mu.Lock()
		o.delayQ = append(o.delayQ, delayed{at: now, snap: snap})
		due := -1
		for i, d := range o.delayQ {
			if now.Sub(d.at) >= time.Duration(delaySec)*time.Second {
				due = i
			}
		}
		if due < 0 {
			// Cap the queue so a huge delay with a fast tick cannot grow unbounded.
			if len(o.delayQ) > 2000 {
				o.delayQ = o.delayQ[len(o.delayQ)-2000:]
			}
			o.mu.Unlock()
			return
		}
		snap = o.delayQ[due].snap
		o.delayQ = o.delayQ[due+1:]
		o.mu.Unlock()
	}
	o.post(cfg, delaySec, snap, st)
}

// drainDelayed sends whatever is still waiting once the game has ended, so the
// public page sees the last delaySec of the match instead of cutting off early.
func (o *Orchestrator) drainDelayed(cfg config.Config, delaySec int) {
	if cfg.Token == "" || delaySec <= 0 {
		return
	}
	now := time.Now()
	o.mu.Lock()
	due := -1
	for i, d := range o.delayQ {
		if now.Sub(d.at) >= time.Duration(delaySec)*time.Second {
			due = i
		}
	}
	if due < 0 {
		o.mu.Unlock()
		return
	}
	snap := o.delayQ[due].snap
	o.delayQ = o.delayQ[due+1:]
	o.mu.Unlock()
	st := Status{InGame: true} // the match's tail: not held back like a lobby frame
	o.post(cfg, delaySec, snap, &st)
}

func (o *Orchestrator) post(cfg config.Config, delaySec int, snap any, st *Status) {
	now := time.Now()
	o.mu.Lock()
	hidden := o.profileHiddenLocked(now)
	o.mu.Unlock()
	if hidden {
		return // off the profile for now; Discord was already updated
	}
	b, ok := o.gate(snap, st.InGame, now) // push_gate.go: skip repeats, trim raw reads
	if !ok {
		st.Pushes = o.pushes
		st.Pushing = true
		return
	}
	if err := poster.Post(cfg.Endpoint, cfg.Token, delaySec, json.RawMessage(b)); err != nil {
		o.failed()
		if errors.Is(err, poster.ErrUnlinked) {
			st.Err = unlinkedMsg
			o.unlinked(cfg.Token)
		} else if errors.Is(err, poster.ErrOutdated) {
			st.Err = "Update required: this version is no longer supported. Get the latest from glow.moe."
			o.mu.Lock()
			o.outdated = true
			o.mu.Unlock()
		} else {
			st.Err = err.Error()
			if poster.Unreachable(err) {
				// The raw text ("wsarecv: forcibly closed...") means nothing to
				// most people; it still goes in the report.
				st.Err = unreachableMsg
			}
			o.mu.Lock()
			o.errKind = "push"
			o.errDetail = err.Error()
			o.mu.Unlock()
		}
		return
	}
	o.sent(b, now)
	o.pushes++
	st.Pushes = o.pushes
	st.Pushing = true
	o.mu.Lock()
	o.lastPushAt = time.Now()
	o.outdated = false
	o.mu.Unlock()
}

func (o *Orchestrator) set(s Status) {
	s.Target = o.clipTarget(s)
	o.mu.Lock()
	if prev := o.status; prev.Err != s.Err || prev.Game != s.Game || prev.InGame != s.InGame {
		applog.Printf("status game=%q inGame=%v detail=%q err=%q", s.Game, s.InGame, s.Detail, s.Err)
	}
	if !o.lastPushAt.IsZero() {
		s.LastPushAt = o.lastPushAt.UnixMilli()
	}
	s.Outdated = o.outdated
	s.League = leagueSupported
	o.status = s
	kind, detail := o.errKind, o.errDetail
	o.errKind, o.errDetail = "", ""
	o.mu.Unlock()
	o.reportErr(s, kind, detail)
	o.emit(s)
}

// clipTarget is what's known of the game's window, for clips.
func (o *Orchestrator) clipTarget(s Status) proc.Target {
	t := proc.Target{Key: s.Game, AppID: s.AppID}
	switch s.Game {
	case "pc":
		t.Exe = o.pcExe
	case "fullscreen":
		t.PID = o.fsPID
	}
	return t
}

// unlinkedMsg is the status line when glow.moe turns this PC's key down.
const unlinkedMsg = "Not linked anymore (unlinked on glow.moe, or your password changed). Use unlink / switch account to link again."

// unreachableMsg is the status line when glow.moe can't be reached at all.
const unreachableMsg = "Can't reach glow.moe: your internet, or your provider blocking it. Trying again."

// Errors that are states, not failures: nothing to fix on our side.
var quietErrors = []string{"not linked", "Not linked anymore", "Update required"}

const (
	reportEvery    = time.Hour // same message at most once per hour
	reportsPerHour = 10        // and never more than this many reports an hour
)

// reportErr sends a status error to glow.moe (once per message per hour,
// capped per hour) so the site's ops page shows what broke on this machine.
func (o *Orchestrator) reportErr(s Status, kind, detail string) {
	msg := s.Err
	if msg == "" {
		return
	}
	if detail != "" {
		msg = detail
	}
	for _, q := range quietErrors {
		if strings.HasPrefix(msg, q) {
			return
		}
	}
	if kind == "" {
		kind = errorKind(msg, s.Game)
	}
	now := time.Now()
	o.mu.Lock()
	cfg := o.cfg
	if last, ok := o.reportedAt[msg]; ok && now.Sub(last) < reportEvery {
		o.mu.Unlock()
		return
	}
	recent := o.reportLog[:0]
	for _, t := range o.reportLog {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	o.reportLog = recent
	if len(recent) >= reportsPerHour || cfg.Token == "" {
		o.mu.Unlock()
		return
	}
	if o.reportedAt == nil {
		o.reportedAt = map[string]time.Time{}
	}
	o.reportedAt[msg] = now
	o.reportLog = append(o.reportLog, now)
	o.mu.Unlock()
	game := s.Game
	if game == "league" {
		game = "lol" // the site's game key
	}
	go func() { _ = poster.Report(pair.BaseFrom(cfg.Endpoint), cfg.Token, kind, msg, game, runtime.GOOS) }()
}

// errorKind sorts a status error into the ops page's buckets.
func errorKind(msg, game string) string {
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "discord"):
		return "discord"
	case game == "league" || strings.Contains(low, "league") || strings.Contains(low, "lcu"):
		return "league"
	case game == "forza":
		return "forza"
	case game == "steam":
		return "steam"
	case strings.Contains(low, "update"):
		return "update"
	}
	return "other"
}

// LeagueSupported reports whether this build reads League of Legends at all
// (Windows only).
func LeagueSupported() bool { return leagueSupported }

var overlayOffline = []byte(`{"live":false,"snapshot":null}`)

// cacheOverlay stores the current League snapshot (masked per the owner's L!VE
// privacy settings) for the local overlay server. Masks a COPY so the raw
// snapshot still goes to glow.moe (which masks at read time; keeping the raw
// push lets un-hiding work). No stream-snipe delay buffer: parity with the server today.
func (o *Orchestrator) cacheOverlay(snap snapshot.Snapshot) {
	snap.Blue = append([]snapshot.Player(nil), snap.Blue...)
	snap.Red = append([]snapshot.Player(nil), snap.Red...)
	o.mu.Lock()
	ls := withShows(o.settings, o.cfg.Shows)
	hideMy, hideEnemy := ls.HideMyName, ls.HideEnemyNames
	look := normalizeLook(ls)
	o.mu.Unlock()
	snap.Mask(hideMy, hideEnemy)
	b, err := json.Marshal(map[string]any{"live": snap.Live, "snapshot": snap, "look": look})
	if err != nil {
		return
	}
	o.mu.Lock()
	o.overlayJSON = b
	o.mu.Unlock()
}

// normalizeLook builds the overlay's visual config (accent + scale + which blocks
// show) for /live.json, mirroring normalizeLiveSettings on the site. Before the
// first successful settings fetch the struct is zero-valued, which would hide
// everything - so an unset (non-hex) accent falls back to the full default card.
func normalizeLook(s liveSettings) map[string]any {
	if !hexColor(s.OverlayAccent) {
		return map[string]any{
			"accent": "#f5c211",
			"scale":  1.0,
			"show":   map[string]any{"stats": true, "spells": true, "runes": true, "mode": "full"},
		}
	}
	scale := s.OverlayScale
	if scale < 0.5 || scale > 2 {
		scale = 1
	}
	mode := "full"
	if s.OverlayShow.Mode == "minimal" {
		mode = "minimal"
	}
	return map[string]any{
		"accent": s.OverlayAccent,
		"scale":  scale,
		"show": map[string]any{
			"stats":  s.OverlayShow.Stats,
			"spells": s.OverlayShow.Spells,
			"runes":  s.OverlayShow.Runes,
			"mode":   mode,
		},
	}
}

// hexColor reports whether s is a #rrggbb color (the shape the site always
// stores overlayAccent in), used to tell a fetched settings struct from a
// zero-valued one.
func hexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, c := range s[1:] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// clearOverlay marks the local overlay as not-live (between games / other titles).
func (o *Orchestrator) clearOverlay() {
	o.mu.Lock()
	o.overlayJSON = overlayOffline
	o.mu.Unlock()
}

// OverlayJSON returns the latest masked League snapshot for the localhost overlay
// server ({live,snapshot} shape, matching /api/live/read).
func (o *Orchestrator) OverlayJSON() []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.overlayJSON == nil {
		return overlayOffline
	}
	return o.overlayJSON
}

func (o *Orchestrator) emit(s Status) {
	o.mu.Lock()
	fn := o.onStatus
	o.mu.Unlock()
	if fn != nil {
		fn(s)
	}
}

// ClipsAllowed: glow.moe offers clips to the linked account.
func (o *Orchestrator) ClipsAllowed() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.cfg.Token != "" && o.settings.Clips
}

// ClipsPaused: glow.moe stopped recording for everyone for now, and its line
// about it ("" for the app's own words).
func (o *Orchestrator) ClipsPaused() (bool, string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.settings.ClipsPause.Recording, o.settings.ClipsPause.Note
}

// ClipsParts is which parts of clips glow.moe opened: GG and counts, the
// Discord webhook, F9 screenshots.
func (o *Orchestrator) ClipsParts() (reactions, webhook, shots bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	on := o.cfg.Token != "" && o.settings.Clips
	return on && o.settings.ClipsReactions, on && o.settings.ClipsWebhook, on && o.settings.ClipsShots
}

// OnStatus is told every status the app sets (the clip buffer follows the
// game with it).
func (o *Orchestrator) OnStatus(fn func(Status)) {
	o.mu.Lock()
	o.onStatus = fn
	o.mu.Unlock()
}

// OnMoment is told each big play the app catches, once, with its line
// ("PENTA KILL as Akali"): the clip buffer saves around it.
func (o *Orchestrator) OnMoment(fn func(text string)) {
	o.mu.Lock()
	o.onMoment = fn
	o.mu.Unlock()
}

// OnMomentAt is OnMoment for a play the game tells about late, with when it
// happened.
func (o *Orchestrator) OnMomentAt(fn func(text string, at time.Time)) {
	o.mu.Lock()
	o.onMomentAt = fn
	o.mu.Unlock()
}

// useApp returns a Discord client connected with appID, reconnecting if the app
// changed (each game has its own app, so "Playing X" reads the game name).
func (o *Orchestrator) useApp(appID string) (*discord.Client, error) {
	if appID == "" {
		return nil, fmt.Errorf("no Discord app id for this game")
	}
	o.mu.Lock()
	if o.dc != nil && o.dcApp == appID {
		dc := o.dc
		o.mu.Unlock()
		return dc, nil
	}
	old := o.dc
	o.dc = nil
	o.dcApp = ""
	o.mu.Unlock()
	if old != nil {
		_ = old.Clear()
		_ = old.Close()
	}
	dc, err := discord.Connect(appID)
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	o.dc = dc
	o.dcApp = appID
	o.mu.Unlock()
	return dc, nil
}

// presence publishes a pre-built activity via the game's own app (so the header
// says "Playing <game>"), throttled to every 5s. The activity already carries
// its images, timestamps and buttons.
func (o *Orchestrator) presence(appID string, a discord.Activity) error {
	o.mu.Lock()
	if o.discordHiddenLocked(time.Now()) {
		// Hidden from the tray: keep Discord empty, report no problem.
		o.mu.Unlock()
		o.clearPresence()
		return nil
	}
	throttled := time.Since(o.lastPresence) < 5*time.Second && o.dcApp == appID
	// A connect that just failed (Discord closed) is not retried on every 1.5s
	// tick either: the pipe probe is ten CreateFile calls.
	failedRecently := time.Since(o.dcFailAt) < 5*time.Second
	failErr := o.dcFailErr
	o.mu.Unlock()
	if throttled {
		return nil
	}
	if failedRecently {
		return errors.New(failErr)
	}
	dc, err := o.useApp(appID)
	if dc == nil {
		if err == nil {
			err = fmt.Errorf("Discord not running")
		}
		o.mu.Lock()
		o.dcFailAt = time.Now()
		o.dcFailErr = err.Error()
		o.mu.Unlock()
		return err
	}
	a = tagGlowButtons(a)
	go func() {
		if err := dc.SetActivity(a); err != nil {
			// Discord went away mid-session: drop this client so the next tick
			// reconnects instead of writing into a dead pipe until the app
			// id changes.
			o.mu.Lock()
			if o.dc == dc {
				o.dc = nil
				o.dcApp = ""
				o.presenceOn = false
			}
			o.mu.Unlock()
			_ = dc.Close()
		}
	}()
	o.mu.Lock()
	o.lastPresence = time.Now()
	o.presenceOn = true
	o.mu.Unlock()
	return nil
}

func (o *Orchestrator) clearPresence() {
	o.mu.Lock()
	dc := o.dc
	on := o.presenceOn
	o.presenceOn = false
	o.mu.Unlock()
	if dc != nil && on {
		go func() { _ = dc.Clear() }()
	}
}

func forzaTitle(gameID string) string {
	switch gameID {
	case "fh6":
		return "Forza Horizon 6"
	case "fh5":
		return "Forza Horizon 5"
	case "fm":
		return "Forza Motorsport"
	}
	return "Forza"
}

func forzaActivity(s *forza.Snapshot, gameID, username string, startMs int64) discord.Activity {
	title := forzaTitle(gameID)
	details := title
	if s.Car.Name != "" {
		details = title + "  ·  " + s.Car.Name
	}
	state := fmt.Sprintf("%d mph  ·  Gear %s", s.Speed, s.Gear)
	if !s.Racing {
		state = "In the menus"
	}
	a := discord.Activity{
		Details:    details,
		State:      state,
		Timestamps: &discord.Timestamps{Start: startMs},
		Assets: &discord.Assets{
			LargeImage: forzaImage, // big: Forza art
			LargeText:  title,
			SmallImage: glowIcon, // corner: glow badge
			SmallText:  "glow.moe",
		},
	}
	if username != "" {
		a.Buttons = []discord.Button{{Label: "View live on Glow", URL: "https://glow.moe/" + username + "/forza"}}
	}
	return a
}

// tftActivity is the TFT presence: the queue, and in a game your best
// champions with their stars.
func tftActivity(s snapshot.Snapshot, started time.Time, username string) discord.Activity {
	t := s.Tft
	details := "Teamfight Tactics"
	if t.Queue != "" {
		details += " · " + t.Queue
	}
	state := tftStateLabel(t.State)
	if t.State == tft.PhasePostGame && t.Place > 0 {
		state = "Finished " + ordinal(t.Place)
	}
	if t.State == tft.PhaseInGame {
		state = tftUnits(t, 3)
		if state == "" && t.Set > 0 {
			state = fmt.Sprintf("Set %d", t.Set)
		}
	}
	// Your Little Legend as the big picture; without it, your strongest
	// champion in a game, and the TFT logo otherwise.
	large, largeText := tftLogo, "Teamfight Tactics"
	if t.CompanionIcon != "" {
		large = t.CompanionIcon
	} else if t.State == tft.PhaseInGame && len(t.Units) > 0 {
		large, largeText = ddragon.TileURL(t.Units[0].ChampKey, 0), t.Units[0].ChampKey
	}
	a := discord.Activity{
		Details: details,
		State:   state,
		Assets:  &discord.Assets{LargeImage: large, LargeText: largeText},
	}
	// The glow badge in the corner, unless the big picture is glow already.
	if large != glowIcon {
		a.Assets.SmallImage, a.Assets.SmallText = glowIcon, "glow.moe"
	}
	if !started.IsZero() {
		a.Timestamps = &discord.Timestamps{Start: started.UnixMilli()}
	}
	if username != "" {
		a.Buttons = []discord.Button{
			{Label: "Watch my game on Glow", URL: "https://glow.moe/" + username + "/tft"},
			{Label: "View my Glow profile", URL: "https://glow.moe/" + username},
		}
	}
	return a
}

// tftLogo is TFT's own logo (from the Riot Client's icon), hosted on glow.moe.
const tftLogo = "https://glow.moe/live/tft-logo.png"

// tftSince is the card's clock: the game's own start in a game, otherwise
// since the client opened (Discord shows a fresh 0:00 with no start).
func tftSince(t tft.State) time.Time {
	if !t.StartedAt.IsZero() {
		return t.StartedAt
	}
	return t.OpenedAt
}

// tftStateLabel is where you are in the TFT client.
func tftStateLabel(state string) string {
	switch state {
	case tft.PhaseInGame:
		return "In a game"
	case tft.PhaseQueue:
		return "In queue"
	case tft.PhasePostGame:
		return "Game over"
	}
	return "In the menus"
}

// tftUnits reads "2★ Varus · 2★ Akali · Xayah": the first n champions.
func tftUnits(t *snapshot.TFT, n int) string {
	var parts []string
	for i, u := range t.Units {
		if i == n {
			break
		}
		if u.Stars > 1 {
			parts = append(parts, fmt.Sprintf("%d★ %s", u.Stars, u.ChampKey))
		} else {
			parts = append(parts, u.ChampKey)
		}
	}
	return strings.Join(parts, " · ")
}

// tftDetail is the app's status line for TFT.
func tftDetail(t *snapshot.TFT, clock string) string {
	return joinDots(tftStateLabel(t.State), t.Queue, clock)
}

// leagueActivity is the rich in-game LoL presence: the champion skin tile (or an
// animated-skin GIF) as the big image, KDA/CS/gold, glow badge + two buttons.
func leagueActivity(s snapshot.Snapshot, gameSeconds float64, username string) discord.Activity {
	me := s.Me
	kda, cs := "", 0
	for _, p := range append(append([]snapshot.Player{}, s.Blue...), s.Red...) {
		if p.IsMe {
			kda, cs = p.Kda, p.Cs
			break
		}
	}
	details := me.ChampName
	if kda != "" {
		details += "   " + kda
	}
	large := me.SkinName
	if large == "" {
		large = me.ChampName
	}
	largeImg := ddragon.TileURL(me.ChampKey, me.Skin)
	if me.SkinVideoUrl != "" {
		if id := ddragon.SkinID(me.ChampKey, me.Skin); id > 0 {
			largeImg = fmt.Sprintf("https://glow.moe/skins/%d.gif", id)
		}
	}
	a := discord.Activity{
		Details:    details,
		State:      fmt.Sprintf("Lv %d  |  %d CS  |  %d gold", me.Level, cs, me.Gold),
		Timestamps: &discord.Timestamps{Start: (time.Now().Unix() - int64(gameSeconds)) * 1000},
		Assets: &discord.Assets{
			LargeImage: largeImg,
			LargeText:  large,
			SmallImage: glowIcon,
			SmallText:  "glow.moe",
		},
	}
	if username != "" {
		a.Buttons = []discord.Button{
			{Label: "🔴 Live game", URL: "https://glow.moe/" + username + "/league"},
			{Label: "View my Glow profile", URL: "https://glow.moe/" + username},
		}
	}
	return a
}

// leagueLobbyActivity is the out-of-game LoL presence (lobby / queue / champ
// select / in the client). It runs under the LoL app, so Discord still reads
// "Playing League of Legends"; the phase + queue/champ land in details/state.
func leagueLobbyActivity(lob *snapshot.Lobby, username string) discord.Activity {
	details := lob.Label // "In a lobby" / "In champion select" / "In the client" and so on
	state := lob.QueueName
	if state == "" {
		state = lob.ModeLabel
	}
	// In champ select the picked champion is the interesting bit.
	if lob.ChampName != "" {
		state = "Locked in " + lob.ChampName
	}
	if state == "" && lob.Level > 0 {
		state = fmt.Sprintf("Level %d", lob.Level)
	}
	// Big image: the picked champ tile if any, else the summoner icon.
	large, largeText := glowIcon, "League of Legends"
	if lob.ChampKey != "" {
		large, largeText = ddragon.TileURL(lob.ChampKey, 0), lob.ChampName
	} else if lob.IconURL != "" {
		large, largeText = lob.IconURL, lob.Summoner
	}
	a := discord.Activity{
		Details: details,
		State:   state,
		Assets: &discord.Assets{
			LargeImage: large,
			LargeText:  largeText,
			SmallImage: glowIcon,
			SmallText:  "glow.moe",
		},
	}
	if username != "" {
		a.Buttons = []discord.Button{
			{Label: "League profile", URL: "https://glow.moe/" + username + "/league"},
			{Label: "View my Glow profile", URL: "https://glow.moe/" + username},
		}
	}
	return a
}

// steamAccount resolves (and remembers) the Steam account signed in on this
// machine. Cached because it comes from a file on disk and the poll loop runs
// every couple of seconds; re-read periodically so switching accounts is picked
// up without a restart.
func (o *Orchestrator) steamAccount() (uint32, bool) {
	o.mu.Lock()
	id, at := o.steamID, o.steamIDAt
	o.mu.Unlock()
	if id != 0 && time.Since(at) < 5*time.Minute {
		return id, true
	}
	if id == 0 && time.Since(at) < 30*time.Second {
		return 0, false // no Steam here; do not stat the disk every tick
	}
	found, ok := steam.AccountID()
	o.mu.Lock()
	o.steamID, o.steamIDAt = found, time.Now()
	o.mu.Unlock()
	return found, ok
}

// How often the Steam community endpoint may be asked, and how long a good
// answer stays usable. The poll loop runs every ~1.5s, which is far too fast for
// this endpoint: hammering it earns throttled empty replies, and each of those
// used to drop the presence and bring it straight back, so the card flickered.
// The grace window keeps the last good answer through a failed poll or two.
//
// Neither delay applies to starting, quitting or switching a game: those come
// from the machine itself and are acted on the moment they happen.
const (
	steamPollEvery = 25 * time.Second
	steamKeepFor   = 90 * time.Second
)

// steamSnapshot returns what Steam last reported, refreshing at most every
// steamPollEvery. A failed refresh does not immediately clear the presence: the
// previous answer stands until it goes stale.
func (o *Orchestrator) steamSnapshot(id uint32) (steam.Snap, bool) {
	o.mu.Lock()
	snap, good, tried, forced := o.steamSnap, o.steamSnapAt, o.steamPollAt, o.steamForced
	o.mu.Unlock()

	// Which game is running is a local question, so it is asked every tick. The
	// endpoint is only consulted for what it alone knows: the game's own status
	// line and the player's Steam profile.
	localID, _, localOK := steam.RunningApp()
	o.mu.Lock()
	prevLocal := o.steamLocalID
	if localOK {
		o.steamLocalID = localID
	}
	o.mu.Unlock()
	// Quitting THIS machine's game clears instantly: no reason to wait out a
	// grace window meant for a network that went quiet. Scoped to the game the
	// machine itself was running, because the card may be showing a game played
	// on another PC, and this machine cannot declare that one closed.
	if localOK && localID == 0 && prevLocal != 0 && snap.AppID == prevLocal {
		o.mu.Lock()
		o.steamSnap, o.steamSnapAt = steam.Snap{}, time.Time{}
		// The session ends with the game: relaunching the same title later
		// starts a new count instead of continuing from the old launch.
		o.steamGameID, o.steamGameAt = 0, time.Time{}
		o.mu.Unlock()
		return steam.Snap{}, false
	}
	// Skipping the interval is a one-off per game, not a standing licence: a game
	// whose name the local library cannot supply, asked while the endpoint is
	// down, would otherwise look freshly switched on every tick forever.
	switched := localOK && localID != 0 && snap.AppID != 0 && localID != snap.AppID && localID != forced

	fresh := !good.IsZero() && time.Since(good) < steamKeepFor
	if !switched && time.Since(tried) < steamPollEvery {
		return snap, fresh && snap.Game != ""
	}

	s, live := steam.Fetch(id)

	o.mu.Lock()
	o.steamPollAt = time.Now()
	if switched {
		o.steamForced = localID
	}
	if live {
		o.steamSnap, o.steamSnapAt = s, time.Now()
	} else if !fresh {
		// Confirmed idle (not a blip): forget the game and its session start.
		o.steamSnap, o.steamSnapAt = steam.Snap{}, time.Time{}
		o.steamGameID, o.steamGameAt = 0, time.Time{}
	}
	snap, fresh = o.steamSnap, live || fresh
	o.mu.Unlock()
	return snap, fresh && snap.Game != ""
}

// steamAppID picks the Discord application to publish a Steam game under.
// Discord ties the "Playing X" headline to the application, not to the payload,
// so using the game's own registered app is what makes it read "Playing
// Unturned". Games Discord does not know fall back to ours, which still shows
// the title on the details line.
// steamPayload is what the profile card on glow.moe receives. The library side
// (playtime, achievements, genres) is already in the site's own database from
// the Steam sync, so only the live half travels: what is running, the game's own
// status line, and the player extras that only the live endpoint knows.
type steamPayload struct {
	Game      string `json:"game"`
	AppID     int    `json:"appId"`
	Title     string `json:"title"`
	Detail    string `json:"detail,omitempty"`
	NonSteam  bool   `json:"nonSteam,omitempty"`
	StartedAt int64  `json:"startedAt"` // ms; drives "42 min this session"
	UpdatedAt int64  `json:"updatedAt"`

	Level      int    `json:"level,omitempty"`
	Avatar     string `json:"avatar,omitempty"`
	Persona    string `json:"persona,omitempty"`
	BadgeName  string `json:"badgeName,omitempty"`
	BadgeDesc  string `json:"badgeDesc,omitempty"`
	BadgeIcon  string `json:"badgeIcon,omitempty"`
	Background string `json:"background,omitempty"`
}

// steamSnapshotPayload builds the push body, stamping the session start so the
// card can count from when this game actually appeared rather than from the
// moment a viewer loaded the page.
func (o *Orchestrator) steamSnapshotPayload(s steam.Snap) steamPayload {
	o.mu.Lock()
	if o.steamGameAt.IsZero() || o.steamGameID != s.AppID {
		o.steamGameID, o.steamGameAt = s.AppID, time.Now()
	}
	started := o.steamGameAt
	o.mu.Unlock()
	return steamPayload{
		Game:       "steam",
		AppID:      s.AppID,
		Title:      s.Game,
		Detail:     s.Detail,
		NonSteam:   s.NonSteam,
		StartedAt:  started.UnixMilli(),
		UpdatedAt:  time.Now().UnixMilli(),
		Level:      s.Level,
		Avatar:     s.Avatar,
		Persona:    s.Persona,
		BadgeName:  s.BadgeName,
		BadgeDesc:  s.BadgeDesc,
		BadgeIcon:  s.BadgeIcon,
		Background: s.Background,
	}
}

// named reports whether the returned application is the game's own, which is
// what decides if the headline already carries the title.
func steamApp(appID int) (app string, named bool) {
	if id, ok := steam.DiscordAppID(appID); ok {
		return strconv.FormatUint(id, 10), true
	}
	return orGlow(""), false
}

// steamAppKind picks which discordApps entry a Steam game runs under. Dota 2
// outside a match still comes through here, and it keeps the same Discord app
// as its matches so the headline doesn't change between them.
func steamAppKind(appID int) string {
	if appID == dota.AppID {
		return "dota"
	}
	return "steam"
}

// steamDetail is the one-line status the app shows for a Steam game.
func steamDetail(s steam.Snap) string {
	if s.Detail != "" {
		return s.Game + " · " + s.Detail
	}
	return s.Game
}

// steamActivity builds the Rich Presence for a Steam game.
//
// Nothing here is per-game: the detail line arrives from Steam already
// rendered, and when Discord knows the game we publish under its own
// application, so a title works the day it ships without anything being
// registered or uploaded on our side.
// steamHints is what glow tells the app about a Steam game for Discord: the
// square icon to use, and whether the game reports its own Rich Presence.
type steamHints struct {
	Icon   string `json:"icon"`
	SelfRP bool   `json:"selfRP"`
}

// steamGameHints asks glow (which holds the SteamGridDB key) for a game's icon
// and self-RP flag. Cached per appid for the process lifetime: one request the
// first time a game appears, none after. A failure returns the zero value,
// which means "no icon, not self-RP" - the safe default that keeps our presence
// behaving as before.
var (
	hintMu    sync.Mutex
	hintCache = map[int]steamHints{}
)

func steamGameHints(endpoint string, appID int) steamHints {
	if appID <= 0 {
		return steamHints{}
	}
	hintMu.Lock()
	cached, hit := hintCache[appID]
	hintMu.Unlock()
	if hit {
		return cached
	}
	u := pair.BaseFrom(endpoint) + "/api/steam/icon?appId=" + strconv.Itoa(appID) + "&os=" + runtime.GOOS
	resp, err := (&http.Client{Timeout: 6 * time.Second}).Get(u)
	if err != nil {
		return steamHints{} // do not cache a transient failure
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return steamHints{}
	}
	var out steamHints
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return steamHints{}
	}
	hintMu.Lock()
	hintCache[appID] = out
	hintMu.Unlock()
	return out
}

func steamActivity(s steam.Snap, username, large string, named bool) discord.Activity {
	// Published under the game's own Discord app, the headline already reads
	// "Playing Unturned", so repeating the title here would print it twice: say
	// where it is running instead. Without a match the headline is our app, and
	// the title has to appear somewhere.
	details := s.Game
	if named {
		details = "on Steam"
	}
	a := discord.Activity{
		Details: details,
		// The game's own line goes in state: it is the field the profile card
		// reads, so the map or mode survives the trip to glow.moe. Omitted by the
		// encoder for the many games that publish none.
		State: s.Detail,
	}
	// The large image is a square icon when glow could resolve one (Discord crops
	// this slot square, so a native icon beats a cropped cover), else the box
	// art, else our own badge. The glow badge always rides the corner, which is
	// why a large image of our own must always be set.
	if large == "" {
		large = steam.CoverImage(s.AppID)
	}
	if large == "" {
		large = glowIcon
	}
	a.Assets = &discord.Assets{
		LargeImage: large,
		LargeText:  s.Game,
		SmallImage: glowIcon,
		SmallText:  "glow.moe",
	}
	if username != "" {
		a.Buttons = []discord.Button{
			{Label: "View my Glow profile", URL: "https://glow.moe/" + username},
		}
	}
	return a
}

// robloxPayload is the profile chip's frame: the experience and when you
// joined. The server (job) id never leaves this PC.
type robloxSnap struct {
	Game      string `json:"game"`
	PlaceID   int64  `json:"placeId"`
	Name      string `json:"name,omitempty"`
	Creator   string `json:"creator,omitempty"`
	Icon      string `json:"icon,omitempty"`
	StartedAt int64  `json:"startedAt,omitempty"`
	UpdatedAt int64  `json:"updatedAt"`
}

func robloxPayload(g roblox.Game) robloxSnap {
	p := robloxSnap{Game: "roblox", PlaceID: g.PlaceID, Name: g.Name, Creator: g.Creator, Icon: g.Icon, UpdatedAt: time.Now().UnixMilli()}
	if !g.JoinedAt.IsZero() {
		p.StartedAt = g.JoinedAt.UnixMilli()
	}
	return p
}

// robloxActivity: under the Roblox app the headline already reads "Playing
// Roblox", so the experience is the details line; under the glow app it has to
// say Roblox too. The server (job) id is never shown: it would let anyone join
// the same server.
func robloxActivity(g roblox.Game, username string, named bool) discord.Activity {
	name := atLeast2(g.Name, "Roblox")
	a := discord.Activity{Details: name}
	if !named && name != "Roblox" {
		a.State = "on Roblox"
	}
	if g.Creator != "" && named {
		a.State = "by " + g.Creator
	}
	if !g.JoinedAt.IsZero() && time.Since(g.JoinedAt) >= 0 && time.Since(g.JoinedAt) < 24*time.Hour {
		a.Timestamps = &discord.Timestamps{Start: g.JoinedAt.UnixMilli()}
	}
	large := g.Icon
	if large == "" {
		large = glowIcon
	}
	a.Assets = &discord.Assets{LargeImage: large, LargeText: name, SmallImage: glowIcon, SmallText: "glow.moe"}
	if g.PlaceID > 0 {
		a.Buttons = append(a.Buttons, discord.Button{Label: "Open game", URL: fmt.Sprintf("https://www.roblox.com/games/%d", g.PlaceID)})
	}
	if username != "" {
		a.Buttons = append(a.Buttons, discord.Button{Label: "View my Glow profile", URL: "https://glow.moe/" + username})
	}
	return a
}

func forzaDetail(fs *forza.Snapshot) string {
	name := fs.Car.Name
	if name == "" {
		name = "Forza"
	}
	return fmt.Sprintf("%s · %d mph · gear %s", name, fs.Speed, fs.Gear)
}

func leagueDetail(champ, clock string) string {
	if champ == "" {
		return "In game · " + clock
	}
	return champ + " · " + clock
}

// readingSince is when this app first saw the member on this series, so the
// Discord line can count time spent reading it. A different series restarts it.
func (o *Orchestrator) readingSince(title string) time.Time {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.readingTitle != title {
		o.readingTitle = title
		o.readingStart = time.Now()
	}
	return o.readingStart
}

// ordinal is "1st", "2nd", "3rd", "4th"... (places 1 to 8 here).
func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}
