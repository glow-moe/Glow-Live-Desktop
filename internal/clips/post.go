package clips

// Posting a clip to glow.moe's Activity, only when the member presses Post on
// one. The clip is made 720p first (small enough for anyone to watch), a
// picture is taken at the moment, glow.moe answers with two upload links
// signed for exactly those sizes, the files go straight to storage, and
// glow.moe is told it's done. A posted clip stays up 30 days; the clip on
// this PC is never touched.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
)

// SiteCall sends one request to glow.moe's clip endpoint (/api/live/clips)
// with the account's key: body as JSON (nil for a GET), the answer decoded
// into out. The status is glow.moe's answer; err is only for no answer.
type SiteCall func(method string, body any, out any) (int, error)

// Posted is where a clip went up, kept in its sidecar.
type Posted struct {
	ID      string `json:"id"`
	Link    string `json:"link"`
	Expires int64  `json:"expires"` // unix ms
}

// PostState is a post in progress, or why the last try failed.
type PostState struct {
	Stage string `json:"stage"` // "preparing" | "uploading" | "finishing" | "error"
	Pct   int    `json:"pct"`
	Err   string `json:"err,omitempty"`
}

// Quota is glow.moe's count of the member's posts (GET /api/live/clips).
type Quota struct {
	Used       int    `json:"used"`
	Limit      int    `json:"limit"`
	NextFree   string `json:"nextFree"`
	Paused     bool   `json:"paused"`
	MaxVideo   int64  `json:"maxVideo"`
	MaxSeconds int    `json:"maxSeconds"`
}

const (
	postHeight  = 720
	postKeep    = 30 * 24 * time.Hour
	postMaxSize = 60 << 20 // glow.moe's own limit, checked again there
)

// postEncoders make the 720p copy: the GPU's encoder when it takes the job,
// else x264. Up to ~5 Mbit/s, so a minute is well under 60 MB.
var postEncoders = [][]string{
	{"-c:v", "h264_nvenc", "-preset", "p5", "-rc", "vbr", "-cq", "26", "-b:v", "4M", "-maxrate", "5M", "-bufsize", "10M", "-pix_fmt", "yuv420p"},
	{"-c:v", "h264_amf", "-quality", "balanced", "-rc", "vbr_peak", "-b:v", "4M", "-maxrate", "5M", "-pix_fmt", "nv12"},
	{"-c:v", "h264_qsv", "-preset", "medium", "-b:v", "4M", "-maxrate", "5M", "-pix_fmt", "nv12"},
	{"-c:v", "libx264", "-preset", "veryfast", "-crf", "24", "-maxrate", "5M", "-bufsize", "10M", "-pix_fmt", "yuv420p"},
}

// GameName is how a game is named on glow.moe's Activity card.
func GameName(game string) string {
	switch game {
	case "league":
		return "League of Legends"
	case "tft":
		return "Teamfight Tactics"
	case "cs2":
		return "Counter-Strike 2"
	}
	if l := GameLabel(game); l != "" {
		return l
	}
	if game == "" {
		return "a game"
	}
	return game
}

// Post starts posting a clip; false when there's no such clip, it's posted
// already or a post of it is running.
func (m *Manager) Post(id string, call SiteCall) bool {
	if !validID(id) || call == nil {
		return false
	}
	dir := m.LibraryDir()
	meta, ok := readMeta(dir, id)
	if !ok || meta.Posted != nil && meta.Posted.Expires > time.Now().UnixMilli() {
		return false
	}
	m.mu.Lock()
	if m.posting == nil {
		m.posting = map[string]*PostState{}
	}
	if st := m.posting[id]; st != nil && st.Stage != "error" {
		m.mu.Unlock()
		return false
	}
	m.posting[id] = &PostState{Stage: "preparing"}
	m.mu.Unlock()
	go func() {
		posted, err := postClip(dir, id, meta, call, func(stage string, pct int) {
			m.mu.Lock()
			m.posting[id] = &PostState{Stage: stage, Pct: pct}
			m.mu.Unlock()
		})
		m.mu.Lock()
		defer m.mu.Unlock()
		if err != nil {
			applog.Printf("clips: post of %s failed: %v", id, err)
			m.posting[id] = &PostState{Stage: "error", Err: err.Error()}
			return
		}
		meta.Posted = &posted
		_ = writeMeta(dir, id, meta)
		delete(m.posting, id)
	}()
	return true
}

// Unpost takes a posted clip down from glow.moe (the clip on this PC stays).
func (m *Manager) Unpost(id string, call SiteCall) bool {
	if !validID(id) || call == nil {
		return false
	}
	dir := m.LibraryDir()
	meta, ok := readMeta(dir, id)
	if !ok || meta.Posted == nil {
		return false
	}
	var out struct {
		OK bool `json:"ok"`
	}
	status, err := call(http.MethodPost, map[string]string{"action": "remove", "id": meta.Posted.ID}, &out)
	if err != nil || status != http.StatusOK {
		return false
	}
	meta.Posted = nil
	_ = writeMeta(dir, id, meta)
	return true
}

// PostedID is the clip's id on glow.moe while it's up there ("" if not).
func (m *Manager) PostedID(id string) string {
	if !validID(id) {
		return ""
	}
	meta, ok := readMeta(m.LibraryDir(), id)
	if !ok || meta.Posted == nil || meta.Posted.Expires <= time.Now().UnixMilli() {
		return ""
	}
	return meta.Posted.ID
}

// Dismiss forgets a failed post's message.
func (m *Manager) Dismiss(id string) {
	m.mu.Lock()
	if st := m.posting[id]; st != nil && st.Stage == "error" {
		delete(m.posting, id)
	}
	m.mu.Unlock()
}

func (m *Manager) postStates() map[string]PostState {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]PostState, len(m.posting))
	for id, st := range m.posting {
		out[id] = *st
	}
	return out
}

func postClip(dir, id string, meta clipMeta, call SiteCall, progress func(stage string, pct int)) (Posted, error) {
	ff := FindFFmpeg()
	if ff == "" {
		return Posted{}, errors.New("ffmpeg isn't on this PC")
	}
	work, err := os.MkdirTemp("", "glow-post-")
	if err != nil {
		return Posted{}, err
	}
	defer os.RemoveAll(work)
	video := filepath.Join(work, "clip.mp4")
	picture := filepath.Join(work, "clip.jpg")
	if err := make720(ff, filepath.Join(dir, id+".mp4"), video); err != nil {
		return Posted{}, err
	}
	offset := meta.Offset
	if offset <= 0 || offset > meta.Seconds {
		offset = meta.Seconds / 2
	}
	if b, err := run(ff, "-hide_banner", "-loglevel", "error", "-y", "-ss", fmt.Sprintf("%.2f", offset), "-i", video,
		"-frames:v", "1", "-vf", "scale=1280:-2", "-q:v", "3", picture); err != nil {
		return Posted{}, fmt.Errorf("the picture didn't work: %s", lastLine(b))
	}
	vs, ps := fileSize(video), fileSize(picture)
	if vs <= 0 || ps <= 0 {
		return Posted{}, errors.New("the 720p copy came out empty")
	}
	if vs > postMaxSize {
		return Posted{}, errors.New("this clip is too big to post")
	}

	var start struct {
		ID      string `json:"id"`
		Video   string `json:"video"`
		Picture string `json:"picture"`
		Error   string `json:"error"`
		Quota   *Quota `json:"quota"`
	}
	title := meta.Title
	if title == "Clip" {
		title = ""
	}
	status, err := call(http.MethodPost, map[string]any{
		"action": "start", "game": GameName(meta.Game), "title": title,
		"seconds": int(meta.Seconds + 0.5), "video": vs, "picture": ps,
	}, &start)
	if err != nil {
		return Posted{}, errors.New("glow.moe can't be reached right now")
	}
	if status != http.StatusOK || start.ID == "" {
		return Posted{}, errors.New(startError(status, start.Error, start.Quota))
	}
	progress("uploading", 0)
	if err := putFile(start.Video, video, "video/mp4", vs+ps, 0, progress); err != nil {
		return Posted{}, err
	}
	if err := putFile(start.Picture, picture, "image/jpeg", vs+ps, vs, progress); err != nil {
		return Posted{}, err
	}
	progress("finishing", 100)
	var done struct {
		OK   bool   `json:"ok"`
		Link string `json:"link"`
	}
	if status, err := call(http.MethodPost, map[string]string{"action": "done", "id": start.ID}, &done); err != nil || status != http.StatusOK || !done.OK {
		return Posted{}, errors.New("glow.moe didn't get the whole clip, try again")
	}
	return Posted{ID: start.ID, Link: done.Link, Expires: time.Now().Add(postKeep).UnixMilli()}, nil
}

// startError says why glow.moe turned the post down.
func startError(status int, code string, q *Quota) string {
	switch code {
	case "limit":
		if q != nil {
			if t, err := time.Parse(time.RFC3339, q.NextFree); err == nil {
				return fmt.Sprintf("You've posted %d clips this month. The next one frees up %s.", q.Limit, t.Local().Format("Jan 2"))
			}
			return fmt.Sprintf("You've posted %d clips this month.", q.Limit)
		}
		return "You've posted all your clips for this month."
	case "paused":
		return "Posting clips is paused for a bit. Try again later."
	case "too-big":
		return "This clip is too big to post."
	case "off", "restricted":
		return "Posting clips isn't open on your account."
	}
	if status == http.StatusUnauthorized {
		return "This PC isn't linked to glow.moe anymore."
	}
	return fmt.Sprintf("glow.moe didn't take the clip (%d)", status)
}

// make720 writes a 720p copy (never bigger than the clip itself), trying the
// GPU encoders before x264.
func make720(ff, src, out string) error {
	var last string
	for _, enc := range postEncoders {
		args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", src, "-t", "65",
			"-map", "0:v:0", "-map", "0:a:0?", "-vf", fmt.Sprintf("scale=-2:'min(%d,ih)'", postHeight)}
		args = append(args, enc...)
		args = append(args, "-g", "120", "-c:a", "aac", "-b:a", "128k", "-ac", "2", "-map_metadata", "-1", "-movflags", "+faststart", out)
		b, err := run(ff, args...)
		if err == nil && fileSize(out) > 0 {
			return nil
		}
		last = lastLine(b)
		_ = os.Remove(out)
	}
	return fmt.Errorf("the 720p copy didn't work: %s", last)
}

func fileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

// putFile sends one file to its upload link. Progress counts across both
// files: done is what went before this one, total both together.
func putFile(url, path, ctype string, total, done int64, progress func(string, int)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	size := fileSize(path)
	body := &countReader{r: f, fn: func(n int64) {
		if total > 0 {
			progress("uploading", int((done+n)*100/total))
		}
	}}
	req, err := http.NewRequest(http.MethodPut, url, body)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", ctype)
	resp, err := (&http.Client{Timeout: 15 * time.Minute}).Do(req)
	if err != nil {
		return errors.New("the upload stopped, check your connection and try again")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the upload was turned down (%d)", resp.StatusCode)
	}
	return nil
}

type countReader struct {
	r    io.Reader
	n    int64
	last time.Time
	fn   func(int64)
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if time.Since(c.last) > 200*time.Millisecond || err == io.EOF {
		c.last = time.Now()
		c.fn(c.n)
	}
	return n, err
}

func readMeta(dir, id string) (clipMeta, bool) {
	var meta clipMeta
	b, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err != nil || json.Unmarshal(b, &meta) != nil {
		return meta, false
	}
	if _, err := os.Stat(filepath.Join(dir, id+".mp4")); err != nil {
		return meta, false
	}
	return meta, true
}

func writeMeta(dir, id string, meta clipMeta) error {
	b, _ := json.MarshalIndent(meta, "", "  ")
	tmp := filepath.Join(dir, id+".json.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, id+".json"))
}
