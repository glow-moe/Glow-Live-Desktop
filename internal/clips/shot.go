package clips

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
)

// Screenshots (the screenshot key, F9 unless the member picked another): the
// game window's picture as it is now, taken from the buffer that's already
// recording (no second capture), saved in the clips folder beside the clips
// as <id>.jpg with its .json (Kind "shot"). They sit in the same gallery, go
// up to glow.moe the same way (logo and address on them) and get pruned with
// the clips.

// DefaultShotKey is the screenshot key until the member picks another.
const DefaultShotKey = "F9"

// shotMaxHeight: a screenshot leaves this PC at most 1080 tall.
const shotMaxHeight = 1080

// area is a window as a share of the screen, each 0 to 1.
type area struct{ x, y, w, h float64 }

// areaOf is window w (left, top, right, bottom) on screen m: the part on the
// screen, when at least half of it is and it's big enough to be a game.
func areaOf(w, m [4]int32) (area, bool) {
	mw, mh := float64(m[2]-m[0]), float64(m[3]-m[1])
	if mw <= 0 || mh <= 0 {
		return area{}, false
	}
	l, t, r, b := max(w[0], m[0]), max(w[1], m[1]), min(w[2], m[2]), min(w[3], m[3])
	if r-l < 320 || b-t < 200 {
		return area{}, false
	}
	whole := float64(w[2]-w[0]) * float64(w[3]-w[1])
	if float64(r-l)*float64(b-t) < whole/2 {
		return area{}, false
	}
	return area{x: float64(l-m[0]) / mw, y: float64(t-m[1]) / mh, w: float64(r-l) / mw, h: float64(b-t) / mh}, true
}

// whole: the window fills the screen (a full-screen game), nothing to cut.
func (a area) whole() bool { return a.x <= 0.002 && a.y <= 0.002 && a.w >= 0.996 && a.h >= 0.996 }

// crop is the ffmpeg crop for the area, even sizes ("" for the whole screen).
func (a area) crop() string {
	if a.whole() {
		return ""
	}
	return fmt.Sprintf("crop=trunc(iw*%.5f/2)*2:trunc(ih*%.5f/2)*2:trunc(iw*%.5f):trunc(ih*%.5f)", a.w, a.h, a.x, a.y)
}

// Shot takes a screenshot of the game in front. False when it can't: the
// buffer isn't recording, screenshots are off, one is being saved, or what's
// in front isn't a game window on the main screen (the desktop, this app).
func (m *Manager) Shot() bool {
	m.mu.Lock()
	rec := m.rec
	if rec == nil || !rec.alive() || !m.live || !m.set.Shots || !m.shotsOpen || m.shooting {
		m.mu.Unlock()
		return false
	}
	a, ok := shotArea()
	if !ok {
		m.mu.Unlock()
		applog.Printf("clips: screenshot skipped, no game window in front")
		return false
	}
	m.shooting = true
	game, source, dir, sound, maxBytes := m.clipGameLocked(), m.game, m.libraryDirLocked(), m.set.Sound, int64(m.set.MaxGB)<<30
	m.mu.Unlock()
	if sound {
		go shotSound()
	}
	go func() {
		c, err := writeShot(rec.ringDir(), dir, game, source, a, time.Now())
		m.mu.Lock()
		m.shooting = false
		cb := m.onSaved
		if err != nil {
			m.lastErr = "Couldn't save the screenshot: " + err.Error()
		}
		m.mu.Unlock()
		if err != nil {
			applog.Printf("clips: screenshot failed: %v", err)
			return
		}
		applog.Printf("clips: screenshot %s (%d bytes)", c.ID, c.Bytes)
		m.mu.Lock()
		note := m.set.Toast
		m.mu.Unlock()
		if note {
			showToast("Screenshot saved", "In your clips")
		}
		prune(dir, maxBytes)
		if cb != nil {
			cb(c)
		}
	}()
	return true
}

// writeShot takes the newest frame in the buffer (the piece being written,
// else the one before), cut to the window, as <id>.jpg in dir.
func writeShot(ring, dir, game, source string, a area, at time.Time) (Clip, error) {
	ff := FindFFmpeg()
	if ff == "" {
		return Clip{}, errors.New("ffmpeg isn't installed")
	}
	// The frame on screen when the key went down is in the buffer a moment later.
	time.Sleep(350 * time.Millisecond)
	files := ringFiles(ring)
	if len(files) == 0 {
		return Clip{}, errors.New("the buffer is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Clip{}, err
	}
	if err := ensureSideDir(dir); err != nil {
		return Clip{}, err
	}
	work, err := os.MkdirTemp("", "glow-shot-")
	if err != nil {
		return Clip{}, err
	}
	defer os.RemoveAll(work)
	id := clipID(pendingSave{title: "Screenshot", game: game, source: source, at: at}, dir)
	out := filepath.Join(dir, id+".jpg")
	vf := "format=yuvj420p"
	if c := a.crop(); c != "" {
		vf = c + "," + vf
	}
	// Newest first: the piece still being written has the frame, unless it
	// only just started.
	for i := len(files) - 1; i >= 0 && i >= len(files)-2; i-- {
		src := filepath.Join(work, fmt.Sprintf("%d.ts", i))
		if copyFile(files[i].path, src) != nil {
			continue
		}
		// -update 1 keeps overwriting the picture: the last frame stays.
		_, _ = run(ff, "-hide_banner", "-loglevel", "error", "-y", "-i", src, "-an", "-vf", vf, "-q:v", "2", "-update", "1", out)
		if fileSize(out) > 0 {
			break
		}
	}
	size := fileSize(out)
	if size <= 0 {
		_ = os.Remove(out)
		return Clip{}, errors.New("no frame to take")
	}
	meta := clipMeta{Kind: "shot", Title: "Screenshot", Game: game, At: at.UnixMilli()}
	b, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(metaFile(dir, id), b, 0o644); err != nil {
		return Clip{}, err
	}
	return Clip{ID: id, Kind: "shot", Title: meta.Title, Game: game, At: meta.At, Bytes: size}, nil
}

// markShot is the screenshot as it leaves this PC: at most 1080 tall, the
// logo and the address in the corner, sized for its height.
func markShot(ff, src, out string, m mark) error {
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", src}
	scale := fmt.Sprintf("scale=-2:'min(%d,ih)'", shotMaxHeight)
	if m.logo != "" {
		args = append(args, "-i", m.logo, "-filter_complex", markFilterAt(m, fontFile(), shotMaxHeight), "-map", "[out]")
	} else {
		args = append(args, "-vf", scale)
	}
	args = append(args, "-frames:v", "1", "-q:v", "3", "-map_metadata", "-1", out)
	b, err := run(ff, args...)
	if err != nil || fileSize(out) <= 0 {
		_ = os.Remove(out)
		return fmt.Errorf("the screenshot copy didn't work: %s", lastLine(b))
	}
	return nil
}

// postShot sends a screenshot up: the picture alone.
func postShot(dir, id string, meta clipMeta, call SiteCall, cut Cut, name string, progress func(stage string, pct int)) (Posted, error) {
	ff := FindFFmpeg()
	if ff == "" {
		return Posted{}, errors.New("ffmpeg isn't on this PC")
	}
	work, err := os.MkdirTemp("", "glow-post-")
	if err != nil {
		return Posted{}, err
	}
	defer os.RemoveAll(work)
	picture := filepath.Join(work, "shot.jpg")
	if err := markShot(ff, filepath.Join(dir, id+".jpg"), picture, clipMark(name)); err != nil {
		return Posted{}, err
	}
	ps := fileSize(picture)
	if ps > shotMaxSize {
		return Posted{}, errors.New("this screenshot is too big to post")
	}
	var start struct {
		ID      string `json:"id"`
		Picture string `json:"picture"`
		Error   string `json:"error"`
		Quota   *Quota `json:"quota"`
	}
	status, err := call(http.MethodPost, map[string]any{"action": "start", "kind": "shot", "game": GameName(meta.Game), "title": cut.titleFor(meta), "picture": ps}, &start)
	if err != nil {
		return Posted{}, offlineErr{"glow.moe can't be reached right now"}
	}
	if status != http.StatusOK || start.ID == "" {
		if start.Error == "off" {
			return Posted{}, errors.New("Posting screenshots isn't open on your account yet.")
		}
		return Posted{}, errors.New(startError(status, start.Error, start.Quota))
	}
	progress("uploading", 0)
	if err := putFile(start.Picture, picture, "image/jpeg", ps, 0, progress); err != nil {
		return Posted{}, err
	}
	progress("finishing", 100)
	var done struct {
		OK      bool   `json:"ok"`
		Review  bool   `json:"review"`
		Link    string `json:"link"`
		Expires string `json:"expires"`
	}
	if status, err := call(http.MethodPost, map[string]string{"action": "done", "id": start.ID}, &done); err != nil {
		return Posted{}, offlineErr{"glow.moe can't be reached right now"}
	} else if status != http.StatusOK || !done.OK {
		return Posted{}, errors.New("glow.moe didn't get the whole screenshot, try again")
	}
	now := time.Now()
	expires := now.Add(postKeep).UnixMilli()
	if t, err := time.Parse(time.RFC3339, done.Expires); err == nil {
		expires = t.UnixMilli()
	}
	return Posted{ID: start.ID, Link: done.Link, Expires: expires, At: now.UnixMilli(), Review: done.Review}, nil
}

// shotMaxSize is what glow.moe takes for one (lib/live/clips CLIP_MAX_SHOT).
const shotMaxSize = 4 << 20
