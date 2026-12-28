package gui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
	"github.com/glow-moe/glow-collector/internal/config"
	"github.com/glow-moe/glow-collector/internal/pair"
	"github.com/glow-moe/glow-collector/internal/poster"
)

// Settings that live on glow.moe (/api/live/prefs): the L!VE settings the
// dashboard's L!VE page has ("What shows up": name masking, the stream
// delay, what the profile shows), and this app's own settings kept for the
// account (cloud save), so a new PC linked to it starts the way the member
// left the last one. The newer copy wins: each side keeps the time it was
// written (Config.CloudAt here).

// syncKeys are the app settings that follow the account: the same list as
// glow.moe's lib/live/app-prefs. The PC's own (start with Windows, the clips
// folder, the sound devices) stay here.
var syncKeys = []string{
	"animePresence", "readingPresence", "musicPresence", "robloxPresence", "steamPresence", "splitcraftPresence",
	"startHidden", "hideOnGame", "autoUpdate", "theme",
	"clipsOn", "clipsBefore", "clipsAfter", "clipsAudio", "clipsHotkey", "clipsKey", "clipsKeySec", "clipsAutoPost", "clipsAutoPerDay", "clipsAutoPublish", "clipsSound", "clipsShots", "clipsShotKey", "clipsToast", "clipsKills",
	"hiddenGames",
}

func cfgMap(c config.Config) map[string]any {
	b, _ := json.Marshal(c)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// cloudPrefs is what of c goes to glow.moe. showsAt goes with it: when "What
// shows up" last changed on any PC, so another PC knows to take glow's copy.
func cloudPrefs(c config.Config) map[string]any {
	m := cfgMap(c)
	out := map[string]any{}
	for _, k := range syncKeys {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	if c.ShowsAt > 1 {
		out["showsAt"] = c.ShowsAt
	}
	return out
}

// takeShows brings "What shows up" in from glow.moe's copy (site) when this
// PC has none yet (a new PC, the first 27.1 start) or another PC changed it
// later (cloudAt, the account's showsAt). A change made here and not up yet
// goes up instead.
func (s *Server) takeShows(site map[string]any, cloudAt int64) {
	s.mu.Lock()
	if s.cfg.ShowsDirty {
		s.mu.Unlock()
		go s.pushShows()
		return
	}
	if site == nil || (s.cfg.ShowsAt != 0 && cloudAt <= s.cfg.ShowsAt) {
		s.mu.Unlock()
		return
	}
	s.cfg.Shows = site
	s.cfg.ShowsAt = cloudAt
	if s.cfg.ShowsAt <= 0 {
		s.cfg.ShowsAt = 1 // taken, older than any change made here
	}
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.Save(cfg)
	s.orch.SetConfig(cfg)
}

var showsMu sync.Mutex

// pushShows sends this PC's "What shows up" to glow.moe (the cloud save,
// which the site also shows visitors by), then the app settings with its
// time. Offline: it stays marked and goes the next time glow answers.
func (s *Server) pushShows() {
	showsMu.Lock()
	defer showsMu.Unlock()
	s.mu.Lock()
	shows, dirty, linked := s.cfg.Shows, s.cfg.ShowsDirty, s.cfg.Token != ""
	s.mu.Unlock()
	if !dirty || !linked || len(shows) == 0 {
		return
	}
	status, err := s.prefsCall(http.MethodPost, map[string]any{"settings": shows}, nil)
	if err != nil || status != http.StatusOK {
		return
	}
	s.mu.Lock()
	s.cfg.ShowsDirty = false
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.Save(cfg)
	s.pushPrefs() // the time it changed, for the other PCs
}

// withCloud is c with the account's settings in (a key glow.moe doesn't have
// goes back to its default: that's how a reset reaches every PC).
func withCloud(c config.Config, prefs map[string]any) config.Config {
	m, def := cfgMap(c), cfgMap(config.Default())
	for _, k := range syncKeys {
		if v, ok := prefs[k]; ok {
			m[k] = v
		} else if d, ok := def[k]; ok {
			m[k] = d
		} else {
			delete(m, k)
		}
	}
	b, _ := json.Marshal(m)
	// Into a zero Config, so a key left out (a default that json omits)
	// comes out as that zero value rather than c's.
	var out config.Config
	if json.Unmarshal(b, &out) != nil {
		return c
	}
	out.Normalize()
	return out
}

type cloudApp struct {
	Prefs map[string]any `json:"prefs"`
	At    int64          `json:"at"`
}

type prefsAnswer struct {
	// Webhook: the member's Discord webhook for their plays, as glow.moe
	// shows it (set, its last 4 characters; never the address).
	Webhook  *webhookState   `json:"webhook"`
	Settings map[string]any  `json:"settings"`
	Rows     map[string]bool `json:"rows"`
	App      *cloudApp       `json:"app"`
}

// prefsCall sends one request to /api/live/prefs with the account's key.
func (s *Server) prefsCall(method string, body any, out any) (int, error) {
	s.mu.Lock()
	base, tok := pair.BaseFrom(s.cfg.Endpoint), s.cfg.Token
	s.mu.Unlock()
	return siteCall(base+"/api/live/prefs", tok, 15*time.Second, method, body, out)
}

// siteCall sends one JSON request to a glow.moe endpoint with the account's
// key and reads the JSON answer into out (nil: not read).
func siteCall(url, tok string, timeout time.Duration, method string, body any, out any) (int, error) {
	if tok == "" {
		return 0, errors.New("not linked")
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("X-Glow-Live-Version", poster.Version())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := poster.Do(&http.Client{Timeout: timeout}, req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
	}
	return resp.StatusCode, nil
}

// useCloud puts the account's settings in when they're newer than this PC's.
func (s *Server) useCloud(app *cloudApp) bool {
	if app == nil {
		return false
	}
	s.mu.Lock()
	if app.At <= s.cfg.CloudAt {
		s.mu.Unlock()
		return false
	}
	s.cfg = withCloud(s.cfg, app.Prefs)
	s.cfg.CloudAt = app.At
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.Save(cfg)
	s.orch.SetConfig(cfg)
	s.clips.SetSettings(clipSettings(cfg))
	applog.Printf("settings: the account's copy from %s is in", time.UnixMilli(app.At).Format(time.RFC3339))
	return true
}

// pullPrefs reads glow.moe's side: the L!VE settings for the window, and the
// account's app settings (in when newer; sent up when glow has none yet).
func (s *Server) pullPrefs() (*prefsAnswer, error) {
	var a prefsAnswer
	status, err := s.prefsCall(http.MethodGet, nil, &a)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, errors.New("glow.moe said " + http.StatusText(status))
	}
	if a.App == nil {
		go s.pushPrefs()
	} else {
		s.useCloud(a.App)
	}
	var cloudAt int64
	if a.App != nil {
		if f, ok := a.App.Prefs["showsAt"].(float64); ok {
			cloudAt = int64(f)
		}
	}
	s.takeShows(a.Settings, cloudAt)
	s.mu.Lock()
	if a.Rows != nil {
		s.lastRows = a.Rows
	}
	s.mu.Unlock()
	return &a, nil
}

var pushMu sync.Mutex

// pushPrefs sends this PC's app settings up as the newest copy.
func (s *Server) pushPrefs() {
	pushMu.Lock()
	defer pushMu.Unlock()
	s.mu.Lock()
	prefs, linked := cloudPrefs(s.cfg), s.cfg.Token != ""
	s.mu.Unlock()
	if !linked {
		return
	}
	at := time.Now().UnixMilli()
	var out struct {
		App *cloudApp `json:"app"`
	}
	status, err := s.prefsCall(http.MethodPost, map[string]any{"app": cloudApp{Prefs: prefs, At: at}}, &out)
	if err != nil || status != http.StatusOK {
		return
	}
	if out.App != nil && out.App.At > at {
		s.useCloud(out.App) // another PC wrote after us
		return
	}
	s.mu.Lock()
	s.cfg.CloudAt = at
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.Save(cfg)
}

// pushPrefsSoon sends the settings a moment after the last change (a run
// of switches goes up once).
func (s *Server) pushPrefsSoon() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pushTimer != nil {
		s.pushTimer.Stop()
	}
	s.pushTimer = time.AfterFunc(3*time.Second, s.pushPrefs)
}

// hPrefs: GET glow.moe's settings for the window; POST {settings} saves
// L!VE settings there; POST {reset: true} puts everything back to defaults,
// there and here (the PC's own too, the link and Start with Windows aside).
func (s *Server) hPrefs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		// The window shows this PC's own copy (27.1); glow.moe gives the rows
		// that apply to the account and the webhook, and the copy when this
		// PC has none yet.
		a, err := s.pullPrefs()
		s.mu.Lock()
		shows, rows := copyShows(s.cfg.Shows), s.lastRows
		s.mu.Unlock()
		if shows == nil {
			msg := "glow.moe can't be reached right now"
			if err != nil {
				msg = err.Error()
			}
			writeJSON(w, map[string]any{"ok": false, "err": msg})
			return
		}
		out := map[string]any{"ok": true, "settings": shows, "rows": rows, "offline": err != nil}
		if a != nil {
			out["webhook"] = a.Webhook
		}
		writeJSON(w, out)
		return
	}
	var body struct {
		Settings    map[string]any `json:"settings"`
		Reset       bool           `json:"reset"`
		Webhook     *string        `json:"webhook"`
		WebhookTest bool           `json:"webhookTest"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body)
	if body.Webhook != nil || body.WebhookTest {
		s.hWebhook(w, body.Webhook, body.WebhookTest)
		return
	}
	if body.Reset {
		var out struct {
			App      *cloudApp      `json:"app"`
			Settings map[string]any `json:"settings"`
		}
		status, err := s.prefsCall(http.MethodPost, map[string]any{"reset": true}, &out)
		if err != nil || status != http.StatusOK {
			writeJSON(w, map[string]any{"ok": false, "err": "glow.moe can't be reached right now"})
			return
		}
		s.mu.Lock()
		s.cfg.ClipsDir, s.cfg.ClipsOut, s.cfg.ClipsMic = "", "", ""
		// What shows up back to glow's defaults here too, with a new time so
		// every other PC takes them.
		s.cfg.Shows, s.cfg.ShowsAt, s.cfg.ShowsDirty = copyShows(out.Settings), time.Now().UnixMilli(), false
		s.mu.Unlock()
		if out.App != nil {
			s.useCloud(out.App)
		}
		s.mu.Lock()
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.Save(cfg)
		s.orch.SetConfig(cfg)
		go s.pushPrefs()
		writeJSON(w, map[string]any{"ok": true, "settings": out.Settings})
		return
	}
	// A change: here first (it works offline), then up to glow.moe.
	if len(body.Settings) == 0 {
		writeJSON(w, map[string]any{"ok": false, "err": "nothing to change"})
		return
	}
	s.mu.Lock()
	shows := copyShows(s.cfg.Shows)
	if shows == nil {
		shows = map[string]any{}
	}
	for k, v := range body.Settings {
		if showKeys[k] {
			shows[k] = v
		}
	}
	s.cfg.Shows, s.cfg.ShowsAt, s.cfg.ShowsDirty = shows, time.Now().UnixMilli(), true
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.Save(cfg)
	s.orch.SetConfig(cfg)
	go s.pushShows()
	writeJSON(w, map[string]any{"ok": true, "settings": copyShows(shows)})
}

// webhookState is the member's Discord webhook as glow.moe shows it.
type webhookState struct {
	On   bool    `json:"on"` // the switch is open for the account
	Set  bool    `json:"set"`
	Ends *string `json:"ends"`
}

// hWebhook saves (or with "" clears) the Discord webhook on glow.moe, or
// sends it a test line. The address goes to glow.moe and nowhere else; the
// app keeps no copy of it.
func (s *Server) hWebhook(w http.ResponseWriter, url *string, test bool) {
	var out struct {
		OK      bool          `json:"ok"`
		Error   string        `json:"error"`
		Test    string        `json:"test"`
		Webhook *webhookState `json:"webhook"`
	}
	body := map[string]any{"webhookTest": true}
	if !test {
		body = map[string]any{"webhook": *url}
	}
	status, err := s.prefsCall(http.MethodPost, body, &out)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "err": "glow.moe can't be reached right now"})
		return
	}
	switch {
	case out.Error == "not-discord":
		writeJSON(w, map[string]any{"ok": false, "err": "That isn't a Discord webhook link. In Discord: Server Settings > Integrations > Webhooks > Copy Webhook URL."})
	case out.Error == "off" || status == http.StatusForbidden:
		writeJSON(w, map[string]any{"ok": false, "err": "This isn't open on your account yet."})
	case status != http.StatusOK || !out.OK:
		writeJSON(w, map[string]any{"ok": false, "err": "That didn't work, try again."})
	case test:
		msg := map[string]string{"sent": "", "none": "Save a webhook first.", "failed": "Discord didn't take it. Check the link is still there.", "slow": "That's a lot of tests. Try again in a few minutes."}[out.Test]
		writeJSON(w, map[string]any{"ok": out.Test == "sent", "err": msg})
	default:
		writeJSON(w, map[string]any{"ok": true, "webhook": out.Webhook})
	}
}

// showKeys are the "What shows up" settings (glow.moe's SITE_KEYS in
// /api/live/prefs): only these are kept in Config.Shows.
var showKeys = map[string]bool{
	"hideEnemyNames": true, "hideMyName": true, "hideMyStats": true, "delaySec": true,
	"gamesOnProfile": true, "showOnLiveTab": true, "activityFeed": true,
	"robloxPresence": true, "steamPresence": true, "psnPresence": true, "psnPage": true,
	"xboxPresence": true, "xboxPage": true, "discordPresence": true,
	"animeOnProfile": true, "animeWidget": true, "mangaOnProfile": true, "musicOnProfile": true,
}

func copyShows(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
