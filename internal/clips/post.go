package clips

// Posting a clip to glow.moe's Activity, only when the member presses Post on
// one. The clip is made 720p first (small enough for anyone to watch), a
// picture is taken at the moment, glow.moe answers with two upload links
// signed for exactly those sizes, the files go straight to storage, and
// glow.moe is told it's done. A posted clip stays up 30 days; the clip on
// this PC is never touched.

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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
	At      int64  `json:"at"`      // when it was sent, unix ms
	// Auto: auto-post sent it. Private: it waits for Publish (only the
	// member sees it on glow.moe).
	Auto    bool `json:"auto,omitempty"`
	Private bool `json:"private,omitempty"`
	// Review: glow.moe has it waiting for staff (a new account's clips).
	Review bool `json:"review,omitempty"`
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
	AutoToday  int    `json:"autoToday"`
	AutoLimit  int    `json:"autoLimit"`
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
// already or a post of it is running. A clip auto-post sent that waits for
// Publish is published instead (nothing to send again).
func (m *Manager) Post(id string, call SiteCall) bool {
	if !validID(id) || call == nil {
		return false
	}
	dir := m.LibraryDir()
	meta, ok := readMeta(dir, id)
	if !ok {
		return false
	}
	if p := meta.Posted; p != nil && p.Expires > time.Now().UnixMilli() {
		if !p.Private {
			return false
		}
		return m.Publish(id, call) == ""
	}
	if !m.beginPost(id) {
		return false
	}
	go func() {
		posted, err := postClip(dir, id, meta, call, false, func(stage string, pct int) { m.setPost(id, stage, pct) })
		m.endPost(dir, id, meta, posted, err)
	}()
	return true
}

// Publish puts a clip auto-post sent on Activity and the plays page. "" when
// it went up, else why not.
func (m *Manager) Publish(id string, call SiteCall) string {
	if !validID(id) || call == nil {
		return "That clip isn't here."
	}
	dir := m.LibraryDir()
	meta, ok := readMeta(dir, id)
	if !ok || meta.Posted == nil || !meta.Posted.Private {
		return "That clip isn't waiting on glow."
	}
	var out struct {
		OK      bool   `json:"ok"`
		Review  bool   `json:"review"`
		Link    string `json:"link"`
		Expires string `json:"expires"`
		Error   string `json:"error"`
		Quota   *Quota `json:"quota"`
	}
	status, err := call(http.MethodPost, map[string]string{"action": "publish", "id": meta.Posted.ID}, &out)
	if err != nil {
		return "glow.moe can't be reached right now"
	}
	if status != http.StatusOK || !out.OK {
		if out.Error == "missing" {
			meta.Posted = nil // its 24 hours ran out on glow.moe
			_ = writeMeta(dir, id, meta)
			return "That one's gone from glow (24 hours passed). Post it again."
		}
		return startError(status, out.Error, out.Quota)
	}
	meta.Posted.Private = false
	meta.Posted.Review = out.Review
	if out.Link != "" {
		meta.Posted.Link = out.Link
	}
	if t, err := time.Parse(time.RFC3339, out.Expires); err == nil {
		meta.Posted.Expires = t.UnixMilli()
	}
	_ = writeMeta(dir, id, meta)
	return ""
}

// ForgetPosted is told a clip changed on glow.moe from somewhere else (the
// "On glow" tab): taken down, the sidecar forgets it; published, it's no
// longer waiting.
func (m *Manager) ForgetPosted(glowID string, removed bool) {
	dir := m.LibraryDir()
	for _, c := range list(dir) {
		meta, ok := readMeta(dir, c.ID)
		if !ok || meta.Posted == nil || meta.Posted.ID != glowID {
			continue
		}
		if removed {
			meta.Posted = nil
		} else {
			meta.Posted.Private = false
			meta.Posted.Expires = time.Now().Add(postKeep).UnixMilli()
		}
		_ = writeMeta(dir, c.ID, meta)
	}
}

// beginPost marks a post of the clip as running; false if one is.
func (m *Manager) beginPost(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.posting == nil {
		m.posting = map[string]*PostState{}
	}
	if st := m.posting[id]; st != nil && st.Stage != "error" {
		return false
	}
	m.posting[id] = &PostState{Stage: "preparing"}
	return true
}

func (m *Manager) setPost(id, stage string, pct int) {
	m.mu.Lock()
	m.posting[id] = &PostState{Stage: stage, Pct: pct}
	m.mu.Unlock()
}

// endPost keeps where the clip went, or why it didn't; true when it went.
func (m *Manager) endPost(dir, id string, meta clipMeta, posted Posted, err error) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		applog.Printf("clips: post of %s failed: %v", id, err)
		m.posting[id] = &PostState{Stage: "error", Err: err.Error()}
		return false
	}
	meta.Posted = &posted
	_ = writeMeta(dir, id, meta)
	delete(m.posting, id)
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

// postClip sends one clip: auto (auto-post) ones wait on glow.moe for Publish.
func postClip(dir, id string, meta clipMeta, call SiteCall, auto bool, progress func(stage string, pct int)) (Posted, error) {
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
	if err := make720(ff, filepath.Join(dir, id+".mp4"), video, logoFile()); err != nil {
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
		"seconds": int(meta.Seconds + 0.5), "video": vs, "picture": ps, "auto": auto,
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
		OK        bool   `json:"ok"`
		Published bool   `json:"published"`
		Review    bool   `json:"review"`
		Link      string `json:"link"`
		Expires   string `json:"expires"`
	}
	if status, err := call(http.MethodPost, map[string]string{"action": "done", "id": start.ID}, &done); err != nil || status != http.StatusOK || !done.OK {
		return Posted{}, errors.New("glow.moe didn't get the whole clip, try again")
	}
	now := time.Now()
	expires := now.Add(postKeep).UnixMilli()
	if t, err := time.Parse(time.RFC3339, done.Expires); err == nil {
		expires = t.UnixMilli()
	}
	return Posted{ID: start.ID, Link: done.Link, Expires: expires, At: now.UnixMilli(), Auto: auto, Private: auto && !done.Published && !done.Review, Review: done.Review}, nil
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
	case "auto-limit":
		return "Auto-post sent all it may today."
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

// The glow logo, bottom right on every clip that leaves this PC (Sam 12-15:
// for everyone for now; Glow+ turning it off is for later).
//
//go:embed watermark.png
var watermarkPNG []byte

// logoFile is the logo on disk for ffmpeg ("" if it can't be written).
func logoFile() string {
	p := filepath.Join(shareDir(), "glow-logo.png")
	if st, err := os.Stat(p); err == nil && st.Size() == int64(len(watermarkPNG)) {
		return p
	}
	if os.MkdirAll(shareDir(), 0o755) != nil || os.WriteFile(p, watermarkPNG, 0o644) != nil {
		return ""
	}
	return p
}

func shareDir() string { return filepath.Join(os.TempDir(), "glow-share") }

// make720 writes a 720p copy (never bigger than the clip itself) with the
// logo in the corner, trying the GPU encoders before x264.
func make720(ff, src, out, logo string) error {
	var last string
	for _, enc := range postEncoders {
		args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", src}
		if logo != "" {
			// The copy is 720p: the logo 60 px tall, 24 px in from the corner.
			args = append(args, "-i", logo, "-t", "65", "-filter_complex",
				fmt.Sprintf("[0:v]scale=-2:'min(%d,ih)'[v];[1:v]scale=-1:60[wm];[v][wm]overlay=x=W-w-24:y=H-h-24[out]", postHeight),
				"-map", "[out]", "-map", "0:a:0?")
		} else {
			args = append(args, "-t", "65", "-map", "0:v:0", "-map", "0:a:0?", "-vf", fmt.Sprintf("scale=-2:'min(%d,ih)'", postHeight))
		}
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

// ShareCopy is the clip as it leaves this PC (720p, with the logo) for Copy
// video: made once, kept a day in %TEMP%\glow-share.
func (m *Manager) ShareCopy(id string) (string, error) {
	src, ok := m.Path(id, "mp4")
	if !ok {
		return "", errors.New("that clip isn't here")
	}
	ff := FindFFmpeg()
	if ff == "" {
		return "", errors.New("ffmpeg isn't on this PC")
	}
	dir := shareDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// Yesterday's copies go.
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".mp4") && time.Since(info.ModTime()) > 24*time.Hour {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	out := filepath.Join(dir, id+".mp4")
	if st, err := os.Stat(out); err == nil && st.Size() > 0 {
		if sst, err := os.Stat(src); err == nil && st.ModTime().After(sst.ModTime()) {
			return out, nil
		}
	}
	tmp := out + ".part.mp4"
	if err := make720(ff, src, tmp, logoFile()); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, out); err != nil {
		return "", err
	}
	return out, nil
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
