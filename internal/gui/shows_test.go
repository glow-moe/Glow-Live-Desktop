package gui

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glow-moe/glow-collector/internal/clips"
	"github.com/glow-moe/glow-collector/internal/config"
	"github.com/glow-moe/glow-collector/internal/orchestrator"
)

// A fake glow.moe /api/live/prefs: its copy of What shows up, the app cloud
// copy, and what was posted.
type fakePrefs struct {
	mu       sync.Mutex
	settings map[string]any
	app      *cloudApp
	posts    []map[string]any
	down     bool
}

func (f *fakePrefs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		http.Error(w, "down", http.StatusBadGateway)
		return
	}
	if r.Method == http.MethodPost {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		f.posts = append(f.posts, body)
		if s, ok := body["settings"].(map[string]any); ok {
			for k, v := range s {
				f.settings[k] = v
			}
		}
		if a, ok := body["app"].(map[string]any); ok {
			at, _ := a["at"].(float64)
			prefs, _ := a["prefs"].(map[string]any)
			f.app = &cloudApp{Prefs: prefs, At: int64(at)}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "settings": f.settings, "app": f.app})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"settings": f.settings, "rows": map[string]bool{"dota": true}, "app": f.app})
}

func testServer(t *testing.T, site *fakePrefs) (*Server, *httptest.Server) {
	t.Setenv("AppData", t.TempDir()) // config.Save goes here, not the real one
	srv := httptest.NewServer(site)
	t.Cleanup(srv.Close)
	cfg := config.Default()
	cfg.Token, cfg.Endpoint = "tok", srv.URL+"/api/live/ingest"
	s := &Server{cfg: cfg, orch: orchestrator.New(cfg), clips: clips.New()}
	return s, srv
}

func getPrefs(t *testing.T, s *Server) map[string]any {
	rec := httptest.NewRecorder()
	s.hPrefs(rec, httptest.NewRequest(http.MethodGet, "/api/prefs", nil))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestShowsLiveInTheApp(t *testing.T) {
	site := &fakePrefs{settings: map[string]any{"hideEnemyNames": true, "delaySec": float64(30)}}
	s, _ := testServer(t, site)

	// First 27.1 start: the PC takes glow's copy.
	out := getPrefs(t, s)
	if out["ok"] != true || out["settings"].(map[string]any)["hideEnemyNames"] != true {
		t.Fatalf("first read: %v", out)
	}
	// Changed on glow.moe's side alone (the old dashboard): the app keeps its own.
	site.mu.Lock()
	site.settings["hideEnemyNames"] = false
	site.mu.Unlock()
	if got := getPrefs(t, s)["settings"].(map[string]any)["hideEnemyNames"]; got != true {
		t.Fatalf("glow's copy won over the app's: %v", got)
	}

	// A change here: saved here first, then up to glow (the cloud save).
	rec := httptest.NewRecorder()
	s.hPrefs(rec, httptest.NewRequest(http.MethodPost, "/api/prefs", strings.NewReader(`{"settings":{"hideMyName":true,"token":"x"}}`)))
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatal(rec.Body.String())
	}
	s.mu.Lock()
	if s.cfg.Shows["hideMyName"] != true || s.cfg.Shows["token"] != nil || s.cfg.ShowsAt < 2 {
		t.Fatalf("local copy %v at %d", s.cfg.Shows, s.cfg.ShowsAt)
	}
	s.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		site.mu.Lock()
		up := site.settings["hideMyName"] == true && site.app != nil && site.app.Prefs["showsAt"] != nil
		site.mu.Unlock()
		if up {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never went up to glow")
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.mu.Lock()
	if s.cfg.ShowsDirty {
		t.Fatal("still marked as not up")
	}
	s.mu.Unlock()
}

func TestShowsOfflineAndAnotherPC(t *testing.T) {
	site := &fakePrefs{settings: map[string]any{"hideEnemyNames": false}}
	s, _ := testServer(t, site)
	getPrefs(t, s)

	// glow.moe down: the change still saves here and the window still reads it.
	site.mu.Lock()
	site.down = true
	site.mu.Unlock()
	rec := httptest.NewRecorder()
	s.hPrefs(rec, httptest.NewRequest(http.MethodPost, "/api/prefs", strings.NewReader(`{"settings":{"hideEnemyNames":true}}`)))
	if out := getPrefs(t, s); out["ok"] != true || out["offline"] != true || out["settings"].(map[string]any)["hideEnemyNames"] != true {
		t.Fatalf("offline read: %v", out)
	}
	time.Sleep(200 * time.Millisecond)
	s.mu.Lock()
	dirty := s.cfg.ShowsDirty
	s.mu.Unlock()
	if !dirty {
		t.Fatal("an offline change lost its mark")
	}
	// Back: the next read sends it up.
	site.mu.Lock()
	site.down = false
	site.mu.Unlock()
	getPrefs(t, s)
	deadline := time.Now().Add(5 * time.Second)
	for {
		site.mu.Lock()
		up := site.settings["hideEnemyNames"] == true && site.app != nil && site.app.Prefs["showsAt"] != nil
		site.mu.Unlock()
		if up {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the offline change never went up")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Another PC changed it later: this one takes glow's copy.
	time.Sleep(100 * time.Millisecond)
	site.mu.Lock()
	site.settings["hideEnemyNames"] = false
	site.app.Prefs["showsAt"] = float64(time.Now().Add(time.Minute).UnixMilli())
	site.app.At = time.Now().Add(time.Minute).UnixMilli()
	site.mu.Unlock()
	if got := getPrefs(t, s)["settings"].(map[string]any)["hideEnemyNames"]; got != false {
		t.Fatalf("the newer change from another PC didn't come: %v", got)
	}
}

func TestSetOff(t *testing.T) {
	l := setOff(nil, "Contagion", true)
	l = setOff(l, "contagion", true)
	l = setOff(l, "league", true)
	if len(l) != 2 || l[0] != "contagion" || l[1] != "league" {
		t.Fatalf("%v", l)
	}
	if l = setOff(l, "CONTAGION", false); len(l) != 1 || l[0] != "league" {
		t.Fatalf("%v", l)
	}
}
