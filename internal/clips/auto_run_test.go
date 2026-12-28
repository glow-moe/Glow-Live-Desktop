package clips

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// TestRunAuto: after the match, a clean penta goes up as waiting-for-Publish;
// a clip with an alt-tab in it stays on this PC.
func TestRunAuto(t *testing.T) {
	ff := FindFFmpeg()
	if ff == "" {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	make1 := func(id, title string, clean bool) {
		if b, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30:duration=3",
			"-c:v", "libx264", "-preset", "ultrafast", filepath.Join(dir, id+".mp4")).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		_ = writeMeta(dir, id, clipMeta{Title: title, Game: "league", At: time.Now().Add(-time.Hour).UnixMilli(), Seconds: 3, Auto: true, Offset: 1, Clean: clean})
	}
	make1("p1", "PENTA KILL as Akali", true)
	make1("a1", "ACE as Akali", false)

	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body) }))
	defer bucket.Close()
	var starts []map[string]any
	review := false
	site := func() SiteCall {
		return func(method string, body any, out any) (int, error) {
			var res any
			if method == http.MethodGet {
				res = map[string]any{"quota": map[string]any{"used": 2, "limit": 20, "autoToday": 0, "autoLimit": 5}}
			} else {
				m, _ := body.(map[string]any)
				if m == nil {
					m = map[string]any{}
					for k, v := range body.(map[string]string) {
						m[k] = v
					}
				}
				switch m["action"] {
				case "start":
					starts = append(starts, m)
					res = map[string]any{"id": "g" + strconv.Itoa(len(starts)), "video": bucket.URL + "/v", "picture": bucket.URL + "/p"}
				case "done":
					direct := starts[len(starts)-1]["auto"] != true // glow.moe: a Post goes up, an auto clip waits
					res = map[string]any{"ok": true, "published": direct && !review, "review": direct && review, "link": "https://glow.moe/melocet/plays?c=g1", "expires": time.Now().Add(24 * time.Hour).Format(time.RFC3339)}
				}
			}
			b, _ := json.Marshal(res)
			return 200, json.Unmarshal(b, out)
		}
	}
	m := New()
	m.SetSettings(Settings{Dir: dir, AutoPost: true, AutoPerDay: 3})
	var told []Clip
	m.SetSite(site, func(c Clip) { told = append(told, c) })
	m.autoQueue = []string{"p1", "a1"}
	m.runAuto()

	if len(starts) != 1 || starts[0]["auto"] != true || starts[0]["title"] != "PENTA KILL as Akali" {
		t.Fatalf("starts: %v", starts)
	}
	meta, _ := readMeta(dir, "p1")
	if meta.Posted == nil || !meta.Posted.Private || !meta.Posted.Auto || meta.Posted.ID != "g1" {
		t.Fatalf("penta sidecar: %+v", meta.Posted)
	}
	if meta, _ := readMeta(dir, "a1"); meta.Posted != nil {
		t.Fatal("the alt-tab clip went")
	}
	if len(told) != 1 {
		t.Fatalf("notices: %d", len(told))
	}
	// Nothing new goes a second time (the penta's kind is done for the day).
	m.autoQueue = []string{"p1"}
	m.runAuto()
	if len(starts) != 1 {
		t.Fatalf("sent again: %v", starts)
	}

	// Publish right away: it goes as the member's own Post, still counted as
	// auto for the day, and never left as waiting. A new account's is in review.
	m.SetSettings(Settings{Dir: dir, AutoPost: true, AutoPerDay: 3, AutoPublish: true})
	make1("k1", "ACE as Jett", true)
	m.autoQueue = []string{"k1"}
	m.runAuto()
	meta, _ = readMeta(dir, "k1")
	if len(starts) != 2 || starts[1]["auto"] != false || meta.Posted == nil || meta.Posted.Private || meta.Posted.Review || !meta.Posted.Auto {
		t.Fatalf("publish right away: %v %+v", starts, meta.Posted)
	}
	review = true
	make1("v1", "VICTORY ROYALE", true)
	m.autoQueue = []string{"v1"}
	m.runAuto()
	meta, _ = readMeta(dir, "v1")
	if len(starts) != 3 || meta.Posted == nil || meta.Posted.Private || !meta.Posted.Review {
		t.Fatalf("in review: %v %+v", starts, meta.Posted)
	}
	if len(told) != 3 {
		t.Fatalf("notices: %d", len(told))
	}
}
