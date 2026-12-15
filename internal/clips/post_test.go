package clips

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStartError(t *testing.T) {
	q := &Quota{Limit: 20, NextFree: "2027-01-05T10:00:00Z"}
	if got := startError(409, "limit", q); !strings.Contains(got, "20 clips") || !strings.Contains(got, "Jan") {
		t.Fatalf("limit: %q", got)
	}
	if got := startError(409, "paused", nil); !strings.Contains(got, "paused") {
		t.Fatalf("paused: %q", got)
	}
	if got := startError(401, "", nil); !strings.Contains(got, "linked") {
		t.Fatalf("401: %q", got)
	}
}

func TestGameName(t *testing.T) {
	for in, want := range map[string]string{"league": "League of Legends", "cs2": "Counter-Strike 2", "fortnite": "Fortnite", "": "a game", "Hades II": "Hades II"} {
		if got := GameName(in); got != want {
			t.Errorf("GameName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestPostClip makes a real 1080p clip with ffmpeg, posts it to a fake
// glow.moe and a fake bucket, and checks the 720p copy, the sizes the
// upload links were asked for and the sidecar afterwards.
func TestPostClip(t *testing.T) {
	ff := FindFFmpeg()
	if ff == "" {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	id := "2026-12-14 21-00-00 PENTAKILL"
	src := filepath.Join(dir, id+".mp4")
	if b, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=60:duration=4",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest", src).CombinedOutput(); err != nil {
		t.Fatalf("make clip: %v %s", err, b)
	}
	meta := clipMeta{Title: "PENTAKILL", Game: "league", At: time.Now().UnixMilli(), Seconds: 4, Auto: true, Offset: 2}
	if err := writeMeta(dir, id, meta); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	got := map[string][]byte{}
	var asked map[string]any
	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		want := r.URL.Query().Get("size")
		if r.Method != http.MethodPut || strconv.Itoa(len(b)) != want || r.Header.Get("Content-Type") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		got[r.URL.Path] = b
	}))
	defer bucket.Close()
	call := func(method string, body any, out any) (int, error) {
		m, _ := body.(map[string]any)
		if s, ok := body.(map[string]string); ok {
			m = map[string]any{}
			for k, v := range s {
				m[k] = v
			}
		}
		var res any
		switch m["action"] {
		case "start":
			asked = m
			res = map[string]any{
				"id":      "clip123",
				"video":   bucket.URL + "/v.mp4?size=" + strconv.FormatInt(m["video"].(int64), 10),
				"picture": bucket.URL + "/p.jpg?size=" + strconv.FormatInt(m["picture"].(int64), 10),
			}
		case "done":
			res = map[string]any{"ok": true, "link": "https://glow.moe/activity?item=clip123"}
		}
		b, _ := json.Marshal(res)
		return 200, json.Unmarshal(b, out)
	}

	m := New()
	m.set.Dir = dir
	if !m.Post(id, call, Cut{}) {
		t.Fatal("Post refused")
	}
	if m.Post(id, call, Cut{}) {
		t.Fatal("a second Post ran while the first did")
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		m.mu.Lock()
		st := m.posting[id]
		m.mu.Unlock()
		if st == nil {
			break
		}
		if st.Stage == "error" {
			t.Fatalf("post failed: %s", st.Err)
		}
		if time.Now().After(deadline) {
			t.Fatal("post didn't finish")
		}
		time.Sleep(200 * time.Millisecond)
	}

	if asked["game"] != "League of Legends" || asked["title"] != "PENTAKILL" || asked["seconds"] != 4 {
		t.Fatalf("asked with %v", asked)
	}
	video := got["/v.mp4"]
	if len(video) == 0 || len(got["/p.jpg"]) == 0 {
		t.Fatalf("uploads: video %d, picture %d", len(video), len(got["/p.jpg"]))
	}
	tmp := filepath.Join(t.TempDir(), "up.mp4")
	_ = os.WriteFile(tmp, video, 0o644)
	probe, _ := exec.Command(ff, "-hide_banner", "-i", tmp).CombinedOutput()
	if !strings.Contains(string(probe), "x720") || !strings.Contains(string(probe), "Audio: aac") {
		t.Fatalf("upload isn't 720p with sound:\n%s", probe)
	}
	clips := m.List()
	if len(clips) != 1 || clips[0].Posted == nil || clips[0].Posted.ID != "clip123" || m.PostedID(id) != "clip123" {
		t.Fatalf("sidecar after post: %+v", clips)
	}
	if m.Post(id, call, Cut{}) {
		t.Fatal("a posted clip was posted again")
	}
	if fileSize(src) == 0 {
		t.Fatal("the clip on this PC went")
	}
}
