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
	"sync"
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
	// Offline: it failed because the internet dropped (the app says when
	// it's back; the member posts it again). Cut: what they had picked, for
	// the post panel to start from.
	Offline bool `json:"offline,omitempty"`
	Cut     *Cut `json:"cut,omitempty"`
}

// offlineErr: glow.moe or the upload couldn't be reached.
type offlineErr struct{ msg string }

func (e offlineErr) Error() string { return e.msg }

func isOffline(err error) bool {
	var o offlineErr
	return errors.As(err, &o)
}

// Quota is glow.moe's count of the member's posts (GET /api/live/clips).
type Quota struct {
	Used       int    `json:"used"`
	Limit      int    `json:"limit"`
	NextFree   string `json:"nextFree"`
	Paused     bool   `json:"paused"`
	Note       string `json:"note"` // what glow.moe says about the pause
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
	case "steam":
		return "Steam" // a clip saved before the app kept the game's own name
	}
	if l := GameLabel(game); l != "" {
		return l
	}
	if game == "" {
		return "a game"
	}
	return game
}

// Cut is what the member chose before posting: a part of the clip (From/To in
// seconds; To 0 = to the end) and whether it goes without sound.
type Cut struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
	Mute bool    `json:"mute"`
	// Title: the member's own name for it ("" keeps the app's: "PENTAKILL").
	// glow.moe's word filter checks it.
	Title string `json:"title,omitempty"`
	// Cover: where in the clip its picture is taken, in seconds (0 = the
	// moment, or the middle).
	Cover float64 `json:"cover,omitempty"`
}

// titleFor is what a clip goes up as: the member's title, else the app's.
func (c Cut) titleFor(meta clipMeta) string {
	if t := cleanTitle(c.Title); t != "" {
		return t
	}
	if meta.Title == "Clip" || meta.Title == "Screenshot" {
		return ""
	}
	return meta.Title
}

// cleanTitle: one line, no control characters, 60 at most (glow.moe's size).
func cleanTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = strings.TrimSpace(string(r[:60]))
	}
	return s
}

// span is the part of a clip of seconds long that c keeps, at least a second.
func (c Cut) span(seconds float64) (from, to float64) {
	from, to = c.From, c.To
	if from < 0 || from >= seconds {
		from = 0
	}
	if to <= 0 || to > seconds {
		to = seconds
	}
	if to-from < 3 && seconds >= 3 { // a cut keeps 3 seconds at least
		from, to = 0, seconds
	}
	return from, to
}

// SetName is the member's glow.moe username, written under the logo on clips
// that leave this PC ("glow.moe/<name>").
func (m *Manager) SetName(name string) {
	m.mu.Lock()
	m.name = cleanName(name)
	m.mu.Unlock()
}

func (m *Manager) nameNow() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.name
}

// cleanName keeps a username to what a username can be (it goes into an
// ffmpeg filter).
func cleanName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-' {
			b.WriteRune(r)
		}
	}
	if b.Len() > 30 {
		return b.String()[:30]
	}
	return b.String()
}

// Post starts posting a clip (cut as the member chose); false when there's no
// such clip, it's posted already or a post of it is running. A clip auto-post
// sent that waits for Publish is published instead (nothing to send again).
func (m *Manager) Post(id string, call SiteCall, cut Cut) bool {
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
		progress := func(stage string, pct int) { m.setPost(id, stage, pct) }
		var posted Posted
		var err error
		if meta.Kind == "shot" {
			posted, err = postShot(dir, id, meta, call, cut, m.nameNow(), progress)
		} else {
			posted, err = postClip(dir, id, meta, call, false, cut, m.nameNow(), progress)
		}
		if err == nil {
			if t := cleanTitle(cut.Title); t != "" {
				meta.Title = t // the gallery shows their title too
			}
		}
		m.endPost(dir, id, meta, posted, err, &cut, call)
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
// endPost notes how a post went. cut is the member's own post (nil for
// auto-post): one that failed offline is remembered and, once glow.moe can
// be reached again, the member hears about it (they post it again, the app
// doesn't on its own).
func (m *Manager) endPost(dir, id string, meta clipMeta, posted Posted, err error, cut *Cut, call SiteCall) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		applog.Printf("clips: post of %s failed: %v", id, err)
		st := &PostState{Stage: "error", Err: err.Error(), Cut: cut}
		if cut != nil && isOffline(err) {
			st.Offline = true
			st.Err = "The internet dropped, so it didn't post. You'll get a note when you're back online."
			m.watchOnlineLocked(call)
		}
		m.posting[id] = st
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
func postClip(dir, id string, meta clipMeta, call SiteCall, auto bool, cut Cut, name string, progress func(stage string, pct int)) (Posted, error) {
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
	from, to := cut.span(meta.Seconds)
	if err := make720(ff, filepath.Join(dir, id+".mp4"), video, clipMark(name), from, to, cut.Mute); err != nil {
		return Posted{}, err
	}
	seconds := to - from
	// The picture: the frame the member picked, else the moment when the cut
	// kept it, else the middle.
	offset := meta.Offset - from
	if cut.Cover > 0 {
		offset = cut.Cover - from
	}
	if offset <= 0 || offset > seconds {
		offset = seconds / 2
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
	status, err := call(http.MethodPost, map[string]any{
		"action": "start", "game": postedGame(id, meta.Game), "title": cut.titleFor(meta),
		"seconds": int(seconds + 0.5), "video": vs, "picture": ps, "auto": auto,
	}, &start)
	if err != nil {
		return Posted{}, offlineErr{"glow.moe can't be reached right now"}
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
	done, err := postDone(call, start.ID, "clip")
	if err != nil {
		return Posted{}, err
	}
	return Posted{ID: start.ID, Link: done.Link, Expires: done.expiresAt, At: time.Now().UnixMilli(), Auto: auto, Private: auto && !done.Published && !done.Review, Review: done.Review}, nil
}

// doneAnswer is glow.moe's answer once a post's files are up.
type doneAnswer struct {
	OK        bool   `json:"ok"`
	Published bool   `json:"published"`
	Review    bool   `json:"review"`
	Link      string `json:"link"`
	Expires   string `json:"expires"`
	expiresAt int64  // Expires in ms, or 30 days from now when it didn't say
}

// postDone tells glow.moe a post's files are all up (what: "clip" or
// "screenshot", for the error).
func postDone(call SiteCall, id, what string) (doneAnswer, error) {
	var done doneAnswer
	if status, err := call(http.MethodPost, map[string]string{"action": "done", "id": id}, &done); err != nil {
		return done, offlineErr{"glow.moe can't be reached right now"}
	} else if status != http.StatusOK || !done.OK {
		return done, fmt.Errorf("glow.moe didn't get the whole %s, try again", what)
	}
	done.expiresAt = time.Now().Add(postKeep).UnixMilli()
	if t, err := time.Parse(time.RFC3339, done.Expires); err == nil {
		done.expiresAt = t.UnixMilli()
	}
	return done, nil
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
		if q != nil && q.Note != "" {
			return q.Note
		}
		return "Posting clips is paused for a bit. Try again later."
	case "auto-limit":
		return "Auto-post sent all it may today."
	case "too-big":
		return "This clip is too big to post."
	case "title":
		return "That title has words glow doesn't allow. Try another one."
	case "off", "restricted":
		return "Posting clips isn't open on your account."
	}
	if status == http.StatusUnauthorized {
		return "This PC isn't linked to glow.moe anymore."
	}
	return fmt.Sprintf("glow.moe didn't take the clip (%d)", status)
}

// The glow logo, bottom right on clips that leave this PC while watermarkOn
// is on (Sam 12-15: off for about a month; Glow+ turning it off is for later).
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

// The logo's font (Mochiy Pop One, the site's wordmark face, SIL OFL), for
// "glow.moe/<name>" under the logo.
//
//go:embed mochiy.ttf
var mochiyTTF []byte

func fontFile() string {
	p := filepath.Join(shareDir(), "mochiy.ttf")
	if st, err := os.Stat(p); err == nil && st.Size() == int64(len(mochiyTTF)) {
		return p
	}
	if os.MkdirAll(shareDir(), 0o755) != nil || os.WriteFile(p, mochiyTTF, 0o644) != nil {
		return ""
	}
	return p
}

// mark is what goes in the corner of a clip that leaves this PC: the logo
// file and, under it, glow.moe/<name> (none when the name isn't known yet).
type mark struct {
	logo, name string
}

// watermarkOn: the logo and the address go on clips that leave this PC. Off
// for now (Sam 12-15: off for about a month, then back at this smaller size).
const watermarkOn = false

// clipMark is what goes on a clip or a screenshot leaving this PC: nothing
// while watermarkOn is off.
func clipMark(name string) mark {
	if !watermarkOn {
		return mark{}
	}
	return mark{logo: logoFile(), name: name}
}

// filterPath writes a file path the way an ffmpeg filter reads it.
func filterPath(p string) string {
	return strings.ReplaceAll(strings.ReplaceAll(filepath.ToSlash(p), ":", `\:`), "'", "")
}

// markFilter is the filtergraph: the picture made 720p, the logo bottom right
// and the member's address under it.
func markFilter(m mark, font string) string { return markFilterAt(m, font, postHeight) }

// markFilterAt is the same at height h (a screenshot is 1080): the logo, the
// gaps and the address grow with it from their 720p sizes.
func markFilterAt(m mark, font string, h int) string {
	px := func(v int) int { return (v*h + postHeight/2) / postHeight }
	// At 720p: the logo 44 px tall, 20 px in from the corner, the address
	// (15 px) under it (Sam 12-15: smaller than the first 60 px).
	f := fmt.Sprintf("[0:v]scale=-2:'min(%d,ih)'[v];[1:v]scale=-1:%d[wm]", h, px(44))
	if m.name == "" || font == "" {
		return f + fmt.Sprintf(";[v][wm]overlay=x=W-w-%d:y=H-h-%d[out]", px(20), px(20))
	}
	return f + fmt.Sprintf(";[v][wm]overlay=x=W-w-%d:y=H-h-%d[o];", px(20), px(38)) +
		fmt.Sprintf("[o]drawtext=fontfile='%s':text='glow.moe/%s':fontsize=%d:fontcolor=white:shadowcolor=black@0.6:shadowx=0:shadowy=%d:x=w-tw-%d:y=h-th-%d[out]", filterPath(font), m.name, px(15), px(2), px(21), px(16))
}

// make720 writes a 720p copy (never bigger than the clip itself) of from..to,
// with the logo in the corner and, mute, no sound, trying the GPU encoders
// before x264. Quiet sound comes out louder (loud.go).
func make720(ff, src, out string, m mark, from, to float64, mute bool) error {
	var last string
	cut := []string{}
	if from > 0 {
		cut = append(cut, "-ss", fmt.Sprintf("%.2f", from))
	}
	dur := "65"
	if to > from {
		dur = fmt.Sprintf("%.2f", to-from)
	}
	sound := []string{"-map", "0:a:0?"}
	if mute {
		sound = []string{"-an"}
	}
	var loud []string
	if !mute {
		if lufs, ok := loudness(ff, src, cut, dur); ok {
			loud = loudFilter(loudGain(lufs))
		}
	}
	encoders := postEncoders
	if loud != nil {
		// Should an ffmpeg not take the filter, the copy goes with its sound as is.
		encoders = append(append([][]string{}, postEncoders...), postEncoders...)
	}
	for i, enc := range encoders {
		if i == len(postEncoders) {
			loud = nil
		}
		args := append([]string{"-hide_banner", "-loglevel", "error", "-y"}, cut...)
		args = append(args, "-i", src)
		if m.logo != "" {
			// The copy is 720p: the logo 60 px tall in the corner, the address under it.
			args = append(args, "-i", m.logo, "-t", dur, "-filter_complex", markFilter(m, fontFile()), "-map", "[out]")
		} else {
			args = append(args, "-t", dur, "-map", "0:v:0", "-vf", fmt.Sprintf("scale=-2:'min(%d,ih)'", postHeight))
		}
		args = append(args, sound...)
		args = append(args, enc...)
		args = append(args, "-g", "120", "-fpsmax", "60")
		if !mute {
			args = append(args, loud...)
			args = append(args, "-c:a", "aac", "-b:a", "128k", "-ac", "2")
		}
		args = append(args, "-map_metadata", "-1", "-movflags", "+faststart", out)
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
	ff := FindFFmpeg()
	if ff == "" {
		return "", errors.New("ffmpeg isn't on this PC")
	}
	dir := shareDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// A screenshot: the picture with the logo and the address.
	if meta, ok := readMeta(m.LibraryDir(), id); ok && meta.Kind == "shot" {
		src, ok := m.Path(id, "jpg")
		if !ok {
			return "", errors.New("that screenshot isn't here")
		}
		out := filepath.Join(dir, id+".jpg")
		if err := markShot(ff, src, out, clipMark(m.nameNow())); err != nil {
			return "", err
		}
		return out, nil
	}
	src, ok := m.Path(id, "mp4")
	if !ok {
		return "", errors.New("that clip isn't here")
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
	if err := make720(ff, src, tmp, clipMark(m.nameNow()), 0, 0, false); err != nil {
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
		return offlineErr{"the upload stopped, check your connection and try again"}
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
	b, err := os.ReadFile(metaFile(dir, id))
	if err != nil || json.Unmarshal(b, &meta) != nil {
		return meta, false
	}
	if _, err := os.Stat(mediaFile(dir, id, meta.Kind)); err != nil {
		return meta, false
	}
	return meta, true
}

// metaMu: one write of a sidecar at a time.
var metaMu sync.Mutex

// writeMeta keeps a clip's sidecar. Whether it's a favorite is taken from
// what's on disk: a post reads the sidecar, then takes minutes to finish, and
// the member may have pressed the star meanwhile (SetFav).
func writeMeta(dir, id string, meta clipMeta) error {
	metaMu.Lock()
	defer metaMu.Unlock()
	if now, ok := readMeta(dir, id); ok {
		meta.Fav = now.Fav
	}
	return saveMeta(dir, id, meta)
}

func saveMeta(dir, id string, meta clipMeta) error {
	b, _ := json.MarshalIndent(meta, "", "  ")
	if err := ensureSideDir(dir); err != nil {
		return err
	}
	tmp := metaFile(dir, id) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, metaFile(dir, id))
}

// onlineEvery is how often the app looks whether glow.moe is back.
const onlineEvery = 30 * time.Second

// OnBackOnline is told, once glow.moe can be reached again, which of the
// member's posts didn't go because the internet dropped (their titles).
func (m *Manager) OnBackOnline(fn func(titles []string)) {
	m.mu.Lock()
	m.onBack = fn
	m.mu.Unlock()
}

// watchOnlineLocked looks every onlineEvery until glow.moe answers, then
// says which posts are waiting. One watch at a time.
func (m *Manager) watchOnlineLocked(call SiteCall) {
	if m.watchingOnline || call == nil {
		return
	}
	m.watchingOnline = true
	go func() {
		for {
			time.Sleep(onlineEvery)
			if status, err := call(http.MethodGet, nil, nil); err == nil && status > 0 && status < 500 {
				break
			}
		}
		m.mu.Lock()
		m.watchingOnline = false
		var titles []string
		dir := m.libraryDirLocked()
		for id, st := range m.posting {
			if st.Stage == "error" && st.Offline {
				t := id
				if meta, ok := readMeta(dir, id); ok {
					t = meta.Title
				}
				titles = append(titles, t)
				st.Err = "You're back online. Post it again when you want."
			}
		}
		fn := m.onBack
		m.mu.Unlock()
		if fn != nil && len(titles) > 0 {
			fn(titles)
		}
	}()
}
