package gui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/glow-moe/glow-collector/internal/clips"
	"github.com/glow-moe/glow-collector/internal/config"
	"github.com/glow-moe/glow-collector/internal/orchestrator"
	"github.com/glow-moe/glow-collector/internal/pair"
	"github.com/glow-moe/glow-collector/internal/poster"
)

// The clip buffer (internal/clips), wired to the app: it follows the game from
// the orchestrator's status, saves on the moments the orchestrator catches,
// and the window lists what it saved. Clips stay on this PC until the member
// posts one to glow.moe's Activity.

func clipSettings(c config.Config) clips.Settings {
	return clips.Settings{On: c.ClipsOn, Before: c.ClipsBefore, After: c.ClipsAfter, Audio: c.ClipsAudio, Hotkey: c.ClipsHotkey, Dir: c.ClipsDir}
}

func (s *Server) wireClips() {
	s.clips = clips.New()
	s.clips.SetSettings(clipSettings(s.cfg))
	s.orch.OnStatus(func(st orchestrator.Status) {
		s.clips.Follow(s.orch.ClipsAllowed(), st.Game, st.InGame && !st.Hidden)
	})
	s.orch.OnMoment(s.clips.Moment)
	s.clips.OnSaved(func(c clips.Clip) {
		s.mu.Lock()
		notify := s.notify
		s.mu.Unlock()
		if notify != nil {
			notify("Clip saved", c.Title+" is in your clips. Open the app to watch it.")
		}
	})
}

// SetNotify registers the tray notice (main wires it on Windows).
func (s *Server) SetNotify(fn func(title, text string)) {
	s.mu.Lock()
	s.notify = fn
	s.mu.Unlock()
}

// Close stops the clip buffer (the app is quitting).
func (s *Server) Close() { s.clips.Close() }

// hClips: GET lists the clips and the buffer's state; POST acts on one.
func (s *Server) hClips(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			Action string `json:"action"`
			ID     string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		ok := false
		switch body.Action {
		case "post":
			ok = s.clips.Post(body.ID, s.clipSite())
			s.dropQuota()
		case "unpost":
			ok = s.clips.Unpost(body.ID, s.clipSite())
			s.dropQuota()
		case "dismiss":
			s.clips.Dismiss(body.ID)
			ok = true
		case "open-post":
			// The Activity card, from glow.moe's own address (not the stored link).
			if pid := s.clips.PostedID(body.ID); pid != "" {
				s.mu.Lock()
				base := pair.BaseFrom(s.cfg.Endpoint)
				s.mu.Unlock()
				openURL(base + "/activity?item=" + url.QueryEscape(pid))
				ok = true
			}
		case "save":
			ok = s.clips.SaveNow()
		case "delete":
			ok = s.clips.Delete(body.ID)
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
	writeJSON(w, map[string]any{"state": st, "clips": s.clips.List(), "quota": s.clipQuota(st.Allowed)})
}

// clipSite is the account's line to glow.moe's clip endpoint.
func (s *Server) clipSite() clips.SiteCall {
	s.mu.Lock()
	base, tok := pair.BaseFrom(s.cfg.Endpoint), s.cfg.Token
	s.mu.Unlock()
	return func(method string, body any, out any) (int, error) {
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
		req, err := http.NewRequest(method, base+"/api/live/clips", rd)
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Glow-Live-Version", poster.Version())
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := poster.Do(&http.Client{Timeout: 20 * time.Second}, req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		if out != nil {
			_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
		}
		return resp.StatusCode, nil
	}
}

// clipQuota is the last count glow.moe gave (nil before the first), asked
// again in the background once it's a minute old.
func (s *Server) clipQuota(allowed bool) *clips.Quota {
	if !allowed {
		return nil
	}
	s.mu.Lock()
	q, due := s.quota, !s.quotaBusy && time.Since(s.quotaAt) > time.Minute
	if due {
		s.quotaBusy = true
	}
	s.mu.Unlock()
	if due {
		call := s.clipSite()
		go func() {
			var out struct {
				Quota *clips.Quota `json:"quota"`
			}
			status, err := call(http.MethodGet, nil, &out)
			s.mu.Lock()
			s.quotaBusy, s.quotaAt = false, time.Now()
			if err == nil && status == http.StatusOK && out.Quota != nil {
				s.quota = out.Quota
			}
			s.mu.Unlock()
		}()
	}
	return q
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
