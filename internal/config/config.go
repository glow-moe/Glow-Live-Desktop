// Package config persists the collector's settings (the push token, target
// endpoint, delay and poll cadence) to a small JSON file in the user config dir.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config is what the GUI edits and the runner reads.
type Config struct {
	// Token pairs the collector to a glow.moe profile (bearer on every push).
	Token string `json:"token"`
	// Endpoint is the ingest URL. Kept configurable for local testing.
	Endpoint string `json:"endpoint"`
	// DelaySec is a stream-snipe delay applied server-side (0 = live).
	DelaySec int `json:"delaySec"`
	// PollMs is how often the live game is polled, in milliseconds.
	PollMs int `json:"pollMs"`
	// LeaguePath optionally points at the League install dir (for the client
	// lockfile) when it isn't in a standard location.
	LeaguePath string `json:"leaguePath"`
	// AnimePresence mirrors what you're watching (fed by the browser extension
	// through glow.moe) to Discord Rich Presence while no game is running.
	AnimePresence bool `json:"animePresence"`
	// ReadingPresence mirrors the manga or webtoon you're reading (browser
	// extension 1.1) to Discord.
	ReadingPresence bool `json:"readingPresence"`
	// MusicPresence mirrors the song playing in a web player (browser
	// extension 1.1) to Discord as "Listening to".
	MusicPresence bool `json:"musicPresence"`
	// RobloxPresence shows the Roblox experience you're in on the profile and Discord (read
	// from Roblox's own log on this PC).
	RobloxPresence bool `json:"robloxPresence"`
	// SteamPresence mirrors the Steam game (and its Rich Presence line) to
	// Discord when no richer source is running.
	SteamPresence bool `json:"steamPresence"`
	// SplitcraftPresence mirrors a session on the SplitCraft Minecraft server
	// (its plugin reports the roster to glow.moe) to Discord Rich Presence.
	SplitcraftPresence bool `json:"splitcraftPresence"`
	// AutoStart launches the app when the computer starts (a Run key on
	// Windows, an XDG autostart entry on Linux). The OS artifact is written or
	// removed when this is toggled; the flag here just drives the checkbox.
	AutoStart bool `json:"autoStart"`
	// StartHidden opens the app straight into the tray instead of on screen.
	StartHidden bool `json:"startHidden"`
	// HideOnGame tucks the window into the tray the moment a game goes live.
	// A missing key stays true, which is the behavior the app always had.
	HideOnGame bool `json:"hideOnGame"`
	// AutoUpdate installs a new release on its own once it has been out a day
	// (time to pull a bad one), never while a game is being read. A missing key
	// stays true.
	AutoUpdate bool `json:"autoUpdate"`
	// "Later" on the update prompt: that release stays quiet until this time
	// (unix ms). A newer release, or the server turning this build away, asks
	// again.
	UpdateLaterVer   string `json:"updateLaterVer,omitempty"`
	UpdateLaterUntil int64  `json:"updateLaterUntil,omitempty"`
	// LastVersion is the build that last ran, so the first start of a newer
	// one shows what changed. WhatsNewSeen is the release whose notes were
	// closed.
	LastVersion  string `json:"lastVersion,omitempty"`
	WhatsNewSeen string `json:"whatsNewSeen,omitempty"`
	// Clips: a rolling buffer of the game while one is live, saved as a clip
	// around a big play or on the clip key. Off until the member turns it on,
	// and only offered where glow.moe allows it for the account. The clips stay
	// on this PC (ClipsDir, "" = Videos\glow-live-clips).
	ClipsOn     bool   `json:"clipsOn"`
	ClipsBefore int    `json:"clipsBefore"` // seconds before the moment
	ClipsAfter  int    `json:"clipsAfter"`  // seconds after it
	ClipsAudio  bool   `json:"clipsAudio"`  // the game's sound (what you hear)
	ClipsHotkey bool   `json:"clipsHotkey"` // the clip key (ClipsKey) saves the last seconds
	ClipsDir    string `json:"clipsDir,omitempty"`
	// Auto-post: the best clean big plays go to glow.moe after the match,
	// waiting there for Publish; ClipsAutoPerDay of them a day (3).
	ClipsAutoPost   bool `json:"clipsAutoPost"`
	ClipsAutoPerDay int  `json:"clipsAutoPerDay"`
	// ClipsAutoPublish: they go up for everyone at once instead of waiting.
	// On, unless the member said yes to Clips while the card still promised
	// "only you see them until you press Publish" (Load).
	ClipsAutoPublish bool `json:"clipsAutoPublish"`
	// The clip key ("F8", "F5", "Alt+F8"...) and how many seconds it saves.
	ClipsKey    string `json:"clipsKey,omitempty"`
	ClipsKeySec int    `json:"clipsKeySec,omitempty"`
	// The output whose sound goes in clips ("" = default) and the mic mixed
	// in ("" = none, "default", or a device id).
	ClipsOut string `json:"clipsOut,omitempty"`
	ClipsMic string `json:"clipsMic,omitempty"`
	// ClipsConsent: the member said yes on the first-run Clips card. Until
	// then nothing records and nothing goes to glow.moe.
	ClipsConsent bool `json:"clipsConsent,omitempty"`
	// ClipsRulesAt: when they said yes to the clip rules (unix ms, 0 = not
	// yet). Nothing is sent to glow.moe on its own before that.
	ClipsRulesAt int64 `json:"clipsRulesAt,omitempty"`
	// ClipsMaxGB: the clips folder's size before the oldest clips go (never
	// posted ones first).
	ClipsMaxGB int `json:"clipsMaxGB,omitempty"`
	// ClipsSound: a short sound when a clip is saved.
	ClipsSound bool `json:"clipsSound"`
	// ClipsShots: the screenshot key works (once glow.moe opens screenshots
	// for the account); ClipsShotKey is that key.
	ClipsShots bool `json:"clipsShots"`
	// ClipsToast: a small note on screen in game (recording, clip saved).
	ClipsToast bool `json:"clipsToast"`
	// ClipsKills: every kill is a clip on this PC, never sent by itself.
	ClipsKills   bool   `json:"clipsKills"`
	ClipsShotKey string `json:"clipsShotKey,omitempty"`
	// ClipsQuality: "" (the game's own size, 60 FPS), "1440p120", "1080p60"
	// or "720p30". ClipsOffGames: games nothing records in, as clips name
	// them ("league", "Contagion"). Both this PC's own.
	ClipsQuality  string   `json:"clipsQuality,omitempty"`
	ClipsOffGames []string `json:"clipsOffGames,omitempty"`
	// ClipsScreenGames: games whose whole screen the member lets clips record,
	// since their window alone can't be. This PC's own.
	ClipsScreenGames []string `json:"clipsScreenGames,omitempty"`
	// Shows is "What shows up" (name masking, the stream delay, what the
	// profile shows): kept here since 27.1, the app's own copy and the one it
	// reads (Sam 12-15). glow.moe keeps a copy as the cloud save, and uses
	// that copy for what it shows visitors. ShowsAt: when it last changed
	// (unix ms; 0 = never taken from glow yet). ShowsDirty: changed here and
	// not on glow yet (it goes up the next time glow.moe answers).
	Shows      map[string]any `json:"shows,omitempty"`
	ShowsAt    int64          `json:"showsAt,omitempty"`
	ShowsDirty bool           `json:"showsDirty,omitempty"`
	// Theme is the window's look: "" (light, the default), "dark", or
	// "system" to match Windows.
	Theme string `json:"theme,omitempty"`
	// Lang is the app's language, "" for the PC's own (internal/lang). Kept on
	// this PC: another one may speak another language.
	Lang string `json:"lang,omitempty"`
	// CloudAt is when the app settings here were last the account's copy on
	// glow.moe (cloud save, unix ms): the newer side wins.
	CloudAt int64 `json:"cloudAt,omitempty"`
	// SeenGames is every Steam game this app has watched run, so the settings can
	// list them for the per-game toggle. Purely local; never sent to glow.
	SeenGames []SeenGame `json:"seenGames"`
	// HiddenGames are the appids the user turned off: the app publishes no
	// presence for them (it leaves Discord to the game, or just stays quiet).
	// Local only.
	HiddenGames []int `json:"hiddenGames"`
}

// SeenGame is one Steam title the app has encountered, remembered so the
// settings list can offer a toggle for it even when it is not running.
type SeenGame struct {
	AppID int    `json:"appId"`
	Name  string `json:"name"`
}

// Default returns sane starting settings (no token yet).
func Default() Config {
	return Config{
		Endpoint:           "https://glow.moe/api/live/ingest",
		DelaySec:           0,
		PollMs:             1500,
		AnimePresence:      true,
		ReadingPresence:    true,
		MusicPresence:      true,
		RobloxPresence:     true,
		SteamPresence:      true,
		SplitcraftPresence: true,
		HideOnGame:         true,
		AutoUpdate:         true,
		AutoStart:          true, // launch with the computer, straight into the tray
		ClipsBefore:        20,
		ClipsAfter:         8,
		ClipsAudio:         true,
		ClipsHotkey:        true,
		ClipsAutoPerDay:    3,
		ClipsAutoPost:      true, // said on the first-run Clips card, with its switch
		ClipsAutoPublish:   true, // the same (Sam 12-28)
		ClipsOn:            true, // the buffer runs only while a game is open; clips stay on the PC
		ClipsKey:           "F8",
		ClipsKeySec:        15,
		ClipsMaxGB:         10,
		ClipsSound:         true,
		ClipsShots:         true,
		ClipsToast:         true,
		ClipsKills:         true,
		ClipsShotKey:       "F9",
	}
}

// Normalize clamps values into safe ranges and fills blanks.
func (c *Config) Normalize() {
	d := Default()
	if c.Endpoint == "" {
		c.Endpoint = d.Endpoint
	}
	if c.PollMs < 500 {
		c.PollMs = d.PollMs
	}
	if c.PollMs > 10000 {
		c.PollMs = 10000
	}
	if c.DelaySec < 0 {
		c.DelaySec = 0
	}
	if c.DelaySec > 600 {
		c.DelaySec = 600
	}
}

// Path is the on-disk config location (.../glow-collector/config.json).
func Path() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "glow-collector", "config.json"), nil
}

// Load reads the config, returning defaults when the file is absent.
func Load() (Config, error) {
	c := Default()
	p, err := Path()
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return Default(), err
	}
	// Yes given to the older card (test builds before DEV22): what it said holds.
	var had struct {
		AutoPublish *bool `json:"clipsAutoPublish"`
	}
	if _ = json.Unmarshal(b, &had); had.AutoPublish == nil && c.ClipsConsent {
		c.ClipsAutoPublish = false
	}
	c.Normalize()
	return c, nil
}

// Save writes the config, creating the directory if needed.
func Save(c Config) error {
	c.Normalize()
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}
