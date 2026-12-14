package gui

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/glow-moe/glow-collector/internal/clips"
	"github.com/glow-moe/glow-collector/internal/config"
	"github.com/glow-moe/glow-collector/internal/orchestrator"
)

// The clip buffer (internal/clips), wired to the app: it follows the game from
// the orchestrator's status, saves on the moments the orchestrator catches,
// and the window lists what it saved. Clips stay on this PC.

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
	writeJSON(w, map[string]any{"state": s.clips.State(), "clips": s.clips.List()})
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
