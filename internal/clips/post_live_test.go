package clips

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestPostLive posts a made-up clip (a test pattern, nothing from the screen)
// to the real glow.moe with GLOW_CLIPS_TOKEN, checks the Activity links play,
// then takes it down. Manual only: GLOW_CLIPS_LIVE=1.
func TestPostLive(t *testing.T) {
	tok := os.Getenv("GLOW_CLIPS_TOKEN")
	if os.Getenv("GLOW_CLIPS_LIVE") != "1" || tok == "" {
		t.Skip("manual")
	}
	base := "https://glow.moe"
	call := func(method string, body any, out any) (int, error) {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, base+"/api/live/clips", rd)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		t.Logf("%s %d %s", method, resp.StatusCode, b)
		if out != nil {
			_ = json.Unmarshal(b, out)
		}
		return resp.StatusCode, nil
	}
	ff := FindFFmpeg()
	dir := t.TempDir()
	id := "glow test clip"
	if b, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=60:duration=6",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=6", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest", filepath.Join(dir, id+".mp4")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	_ = writeMeta(dir, id, clipMeta{Title: "TEST CLIP", Game: "league", At: time.Now().UnixMilli(), Seconds: 6, Offset: 3})
	m := New()
	m.set.Dir = dir
	if !m.Post(id, call, Cut{}) {
		t.Fatal("refused")
	}
	for i := 0; i < 300; i++ {
		m.mu.Lock()
		st := m.posting[id]
		m.mu.Unlock()
		if st == nil {
			break
		}
		if st.Stage == "error" {
			t.Fatalf("post: %s", st.Err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	pid := m.PostedID(id)
	t.Logf("posted %s", pid)
	if pid == "" {
		t.Fatal("not posted")
	}
	var q struct{ Quota Quota }
	call(http.MethodGet, nil, &q)
	t.Logf("quota after: %+v", q.Quota)
	if os.Getenv("GLOW_CLIPS_KEEP") == "1" {
		return
	}
	if !m.Unpost(id, call) {
		t.Fatal("take down failed")
	}
}
