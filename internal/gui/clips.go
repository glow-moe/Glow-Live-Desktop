package gui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
	"github.com/glow-moe/glow-collector/internal/clips"
	"github.com/glow-moe/glow-collector/internal/config"
	"github.com/glow-moe/glow-collector/internal/lang"
	"github.com/glow-moe/glow-collector/internal/orchestrator"
	"github.com/glow-moe/glow-collector/internal/pair"
)

// The clip buffer (internal/clips), wired to the app: it follows the game from
// the orchestrator's status, saves on the moments the orchestrator catches,
// and the window lists what it saved. Clips stay on this PC until the member
// posts one to glow.moe's Activity.

func clipSettings(c config.Config) clips.Settings {
	// Nothing records and nothing goes up before the member's yes on the
	// first-run Clips card (ClipsConsent).
	return clips.Settings{On: c.ClipsOn && c.ClipsConsent, Before: c.ClipsBefore, After: c.ClipsAfter, Audio: c.ClipsAudio, Hotkey: c.ClipsHotkey && c.ClipsConsent, Dir: c.ClipsDir,
		AutoPost: c.ClipsAutoPost && c.ClipsConsent && c.ClipsRulesAt > 0, AutoPerDay: c.ClipsAutoPerDay, AutoPublish: c.ClipsAutoPublish, Key: c.ClipsKey, KeySec: c.ClipsKeySec, Out: c.ClipsOut, Mic: c.ClipsMic,
		MaxGB: c.ClipsMaxGB, Sound: c.ClipsSound, Shots: c.ClipsShots && c.ClipsConsent, ShotKey: c.ClipsShotKey, Toast: c.ClipsToast, Kills: c.ClipsKills,
		Quality: c.ClipsQuality, OffGames: c.ClipsOffGames, ScreenGames: c.ClipsScreenGames}
}

func (s *Server) wireClips() {
	s.clips = clips.New()
	s.clips.SetSettings(clipSettings(s.cfg))
	go s.clips.Heartbeat(applog.Printf)
	go s.followBadges()
	s.orch.OnStatus(func(st orchestrator.Status) {
		_, _, shots := s.orch.ClipsParts()
		s.clips.AllowShots(shots)
		s.clips.Pause(s.orch.ClipsPaused())
		s.clips.SetTarget(st.Target)
		s.clips.Follow(s.orch.ClipsAllowed(), st.Game, st.GameName, st.InGame && !st.Hidden)
		s.clips.FollowMatch(s.orch.Match())
		s.leagueHistory(st.Game, st.InGame)
	})
	s.orch.OnMoment(s.clips.Moment)
	s.orch.OnMomentAt(s.clips.MomentAt)
	// VALORANT: each round put aside, the big ones kept once the match's
	// details are in (orchestrator/valorant_rounds.go, clips/rounds.go).
	s.orch.OnRound(s.clips.RoundEnd)
	s.orch.OnRounds(func(session string, keep map[int]string) { go s.clips.KeepRounds(session, keep) })
	s.clips.SetSite(s.clipSite, func(c clips.Clip) {
		s.dropQuota()
		s.mu.Lock()
		notify := s.notify
		s.mu.Unlock()
		if notify != nil {
			s.mu.Lock()
			s.clipNoticeAt = time.Now()
			s.mu.Unlock()
			switch {
			case c.Posted != nil && c.Posted.Review:
				notify("Sent to glow", c.Title+" shows up after a quick look from us.")
			case c.Posted != nil && !c.Posted.Private:
				notify("Published on glow", c.Title+" is up for everyone. Click to see it.")
			default:
				notify("Ready on glow", c.Title+" is waiting for you. Click to publish it.")
			}
		}
	})
	// A post the internet ate: say so once glow.moe answers again. The member
	// posts it again; the app doesn't on its own (Sam 12-15).
	s.clips.OnBackOnline(func(titles []string) {
		s.mu.Lock()
		notify := s.notify
		s.clipNoticeAt = time.Now()
		s.mu.Unlock()
		if notify == nil {
			return
		}
		what := titles[0] + " didn't post"
		if len(titles) > 1 {
			what = fmt.Sprintf("%d clips didn't post", len(titles))
		}
		notify("You're back online", what+" while you were offline. Click to post it again.")
	})
	// The game ended with clips: the window comes up on Clips, so nobody forgets
	// they're there (and the auto clips waiting 24 hours). No notice to click
	// first (Sam 12-17).
	s.clips.OnSession(func(n int) {
		if n <= 0 {
			return
		}
		s.mu.Lock()
		s.openClips = true
		show := s.showWindow
		s.mu.Unlock()
		if show != nil {
			show()
		}
	})
	// No notice per clip mid-match: the click sound says it, the game's end
	// says how many.
}

// SetNotify registers the tray notice (main wires it on Windows).
func (s *Server) SetNotify(fn func(title, text string)) {
	s.mu.Lock()
	s.notify = func(title, text string) { fn(lang.T(title), lang.T(text)) }
	s.mu.Unlock()
}

// Close stops the clip buffer (the app is quitting).
func (s *Server) Close() { s.clips.Close() }

// hClips: GET lists the clips and the buffer's state; POST acts on one.
func (s *Server) hClips(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			Action string   `json:"action"`
			ID     string   `json:"id"`
			IDs    []string `json:"ids"` // delete-many
			GlowID string   `json:"glowId"`
			// Post: the part kept and whether it goes without sound.
			From float64 `json:"from"`
			To   float64 `json:"to"`
			Mute bool    `json:"mute"`
			// The member's own title and cover frame (the post panel).
			Title string  `json:"title"`
			Cover float64 `json:"cover"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		ok := false
		switch body.Action {
		case "post":
			ok = s.clips.Post(body.ID, s.clipSite(), clips.Cut{From: body.From, To: body.To, Mute: body.Mute, Title: body.Title, Cover: body.Cover})
			s.dropQuota()
		case "unpost":
			ok = s.clips.Unpost(body.ID, s.clipSite())
			s.dropQuota()
		case "publish":
			msg := s.clips.Publish(body.ID, s.clipSite())
			s.dropQuota()
			writeJSON(w, map[string]any{"ok": msg == "", "err": msg})
			return
		case "glow-publish", "glow-remove":
			// A clip on glow, by its id there (it may be gone from this PC).
			ok = s.glowClip(body.Action, body.GlowID)
			s.dropQuota()
		case "glow-pin", "glow-unpin":
			// Pin one to the profile (kept past the 30 days), or unpin it.
			msg := s.glowPin(body.GlowID, body.Action == "glow-pin")
			s.dropQuota()
			writeJSON(w, map[string]any{"ok": msg == "", "err": msg})
			return
		case "plays":
			if r := s.clipRemoteNow(true); r != nil && r.Plays != "" {
				s.mu.Lock()
				base := pair.BaseFrom(s.cfg.Endpoint)
				s.mu.Unlock()
				if strings.HasPrefix(r.Plays, base+"/") {
					openURL(r.Plays)
					ok = true
				}
			}
		case "copy-file":
			// The clip on the clipboard (the share copy: 720p, with the logo):
			// Ctrl+V in Discord attaches it.
			p, err := s.clips.ShareCopy(body.ID)
			if err == nil {
				err = clips.CopyFile(p)
			}
			if err != nil {
				writeJSON(w, map[string]any{"ok": false, "err": err.Error()})
				return
			}
			ok = true
		case "devices":
			outs, mics, err := clips.AudioDevices()
			writeJSON(w, map[string]any{"ok": err == nil, "outs": outs, "mics": mics})
			return
		case "folder-pick":
			if p, picked := clips.PickFolder("Where should your clips go?"); picked {
				s.setClipsDir(p)
				ok = true
			}
		case "folder-reset":
			s.setClipsDir("")
			ok = true
		case "get-ffmpeg":
			// Try again: fetch ffmpeg now (it went wrong before).
			s.clips.GetFFmpeg(true)
			ok = true
		case "dismiss":
			s.clips.Dismiss(body.ID)
			ok = true
		case "open-post":
			// From glow.moe's own address (not the stored link).
			if pid := s.clips.PostedID(body.ID); pid != "" {
				s.mu.Lock()
				base := pair.BaseFrom(s.cfg.Endpoint)
				s.mu.Unlock()
				// The clip's own page (its plays page) when glow said where it is.
				if r := s.clipRemoteNow(true); r != nil && strings.HasPrefix(r.Plays, base+"/") {
					openURL(r.Plays + "?c=" + url.QueryEscape(pid))
				} else {
					openURL(base + "/activity?item=" + url.QueryEscape(pid))
				}
				ok = true
			}
		case "save":
			ok = s.clips.SaveNow()
		case "fav", "unfav":
			ok = s.clips.SetFav(body.ID, body.Action == "fav")
		case "delete":
			ok = s.clips.Delete(body.ID)
		case "delete-many":
			// Several at once from this PC (a clip on glow stays there).
			n := 0
			for _, id := range body.IDs {
				if n < 500 && s.clips.Delete(id) {
					n++
				}
			}
			writeJSON(w, map[string]any{"ok": true, "deleted": n})
			return
		case "play":
			if p, found := s.clips.Path(body.ID, "mp4"); found {
				openFile(p)
				ok = true
			}
		case "reveal":
			if p, found := s.clips.Path(body.ID, "mp4"); found {
				reveal(p)
				ok = true
			}
		case "folder":
			openFile(s.clips.LibraryDir())
			ok = true
		}
		writeJSON(w, map[string]any{"ok": ok})
		return
	}
	st := s.clips.State()
	remote := s.clipRemoteNow(st.Allowed)
	var quota *clips.Quota
	if remote != nil {
		quota = remote.Quota
	}
	list := s.clips.List()
	writeJSON(w, map[string]any{"state": st, "clips": list, "matches": s.clips.Matches(list), "quota": quota, "glow": remote})
}

// withRules tells glow.moe when the member said yes to the clip rules, with
// each upload it starts: the account keeps the first.
func withRules(body any, at int64) {
	if m, ok := body.(map[string]any); ok && m["action"] == "start" && at > 0 {
		m["rulesAt"] = at
	}
}

// clipSite is the account's line to glow.moe's clip endpoint.
func (s *Server) clipSite() clips.SiteCall {
	s.mu.Lock()
	base, tok, name, rulesAt := pair.BaseFrom(s.cfg.Endpoint), s.cfg.Token, s.username, s.cfg.ClipsRulesAt
	s.mu.Unlock()
	s.clips.SetName(name) // glow.moe/<name> under the logo
	return func(method string, body any, out any) (int, error) {
		withRules(body, rulesAt)
		return siteCall(base+"/api/live/clips", tok, 20*time.Second, method, body, out)
	}
}

// clipRemote is what glow.moe has of this account's clips: the month's
// count, the plays page, and each clip up there (the "On glow" tab).
type clipRemote struct {
	Quota *clips.Quota `json:"quota"`
	Plays string       `json:"plays"`
	// Pins: how many are pinned to the profile, of how many the account gets.
	Pins *struct {
		Used  int `json:"used"`
		Limit int `json:"limit"`
	} `json:"pins"`
	Clips []struct {
		ID        string `json:"id"`
		Kind      string `json:"kind"` // "shot": a screenshot
		Views     int    `json:"views"`
		Pinned    bool   `json:"pinned"`
		Game      string `json:"game"`
		Title     string `json:"title"`
		Seconds   int    `json:"seconds"`
		Auto      bool   `json:"auto"`
		Published bool   `json:"published"`
		Status    string `json:"status"` // "ready", or "review" (waits for staff), "held" (hidden after reports)
		Link      string `json:"link"`
		At        string `json:"at"`
		Expires   string `json:"expires"`
	} `json:"clips"`
}

// clipRemoteNow is the last answer (nil before the first), asked again in the
// background once it's a minute old.
func (s *Server) clipRemoteNow(allowed bool) *clipRemote {
	if !allowed {
		return nil
	}
	s.mu.Lock()
	r, due := s.remote, !s.quotaBusy && time.Since(s.quotaAt) > time.Minute
	if due {
		s.quotaBusy = true
	}
	s.mu.Unlock()
	if due {
		call := s.clipSite()
		go func() {
			var out clipRemote
			status, err := call(http.MethodGet, nil, &out)
			s.mu.Lock()
			s.quotaBusy, s.quotaAt = false, time.Now()
			if err == nil && status == http.StatusOK && out.Quota != nil {
				s.remote = &out
			}
			s.mu.Unlock()
		}()
	}
	return r
}

// glowClip publishes or takes down one clip on glow.moe by its id there.
func (s *Server) glowClip(action, id string) bool {
	if id == "" || len(id) > 40 {
		return false
	}
	what := "publish"
	if action == "glow-remove" {
		what = "remove"
	}
	var out struct {
		OK bool `json:"ok"`
	}
	status, err := s.clipSite()(http.MethodPost, map[string]string{"action": what, "id": id}, &out)
	if err != nil || status != http.StatusOK || !out.OK {
		return false
	}
	s.clips.ForgetPosted(id, what == "remove")
	return true
}

// glowPin pins a clip on glow.moe to the profile, or unpins it. "" when it
// worked, else why not.
func (s *Server) glowPin(id string, on bool) string {
	if id == "" || len(id) > 40 {
		return "That clip isn't on glow anymore."
	}
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Limit int    `json:"limit"`
	}
	status, err := s.clipSite()(http.MethodPost, map[string]any{"action": "pin", "id": id, "on": on}, &out)
	if err != nil {
		return "glow.moe can't be reached right now."
	}
	if out.Error == "full" {
		if out.Limit == 1 {
			return "You've pinned 1 already. Unpin it first, or get Glow+ to pin 4."
		}
		return fmt.Sprintf("You've pinned %d. Unpin one first.", out.Limit)
	}
	if status != http.StatusOK || !out.OK {
		return "That clip isn't on glow anymore."
	}
	return ""
}

// setClipsDir moves where new clips go ("" = Videos\glow-live-clips). Clips
// already saved stay where they are.
func (s *Server) setClipsDir(dir string) {
	s.mu.Lock()
	s.cfg.ClipsDir = dir
	s.cfg.Normalize()
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.Save(cfg)
	s.clips.SetSettings(clipSettings(cfg))
}

// dropQuota asks for the count again on the next look (a post changed it).
func (s *Server) dropQuota() {
	s.mu.Lock()
	s.quotaAt = time.Time{}
	s.mu.Unlock()
}

// hClipFile serves a clip's picture or video to the window.
func (s *Server) hClipFile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.clips.Path(r.URL.Query().Get("id"), r.URL.Query().Get("ext"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, p)
}

// openFile opens a file or folder the way a double click would.
func openFile(path string) {
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("explorer", filepath.Clean(path)).Start()
	case "darwin":
		_ = exec.Command("open", path).Start()
	default:
		_ = exec.Command("xdg-open", path).Start()
	}
}

func clipsParts(o *orchestrator.Orchestrator) map[string]bool {
	r, w, sh := o.ClipsParts()
	return map[string]bool{"reactions": r, "webhook": w, "shots": sh && clips.Supported()}
}
