// Package clips keeps the last minute or so of the game in a rolling buffer
// and turns it into a clip when a big play happens (a penta, an ace) or the
// member presses the clip key. Clips stay on this PC, in the member's Videos
// folder; one goes to glow.moe only when the member posts it (post.go).
//
// The recorder is ffmpeg: the screen through Desktop Duplication, encoded on
// the GPU when there is one, written as 2 second MPEG-TS pieces that wrap
// around. Saving a clip copies the pieces around the moment and joins them
// without encoding again, so it costs a second of disk work, not a re-encode.
package clips

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/glow-moe/glow-collector/internal/applog"
	"github.com/glow-moe/glow-collector/internal/proc"
)

const (
	segSeconds = 2  // length of one buffer piece
	segWrap    = 60 // pieces kept: two minutes, a whole clip and the wait for a penta (chain.go)
	maxClipSec = 60 // a run of moments merges into one clip up to this long
	keepClips  = 200
	keepBytes  = 10 << 30 // 10 GB of clips before the oldest go, unless set
	// The buffer keeps running this long after a game ends, so a moment read
	// from the end of game screen still has its seconds.
	stopGrace = 20 * time.Second
)

// Settings is the member's choice, from the app's config.
type Settings struct {
	On     bool
	Before int // seconds kept before the moment
	After  int // seconds kept after it
	Audio  bool
	Hotkey bool
	Dir    string // where clips go; "" = Videos\glow-live-clips
	// AutoPost: send the best clean big plays to glow.moe after the match,
	// waiting there for Publish (auto.go). AutoPerDay: how many a day (3).
	// AutoPublish: they go up like the member's own Post, no waiting.
	AutoPost    bool
	AutoPerDay  int
	AutoPublish bool
	// Key is the clip key ("Alt+F8", "F5"...), KeySec how much it saves.
	Key    string
	KeySec int
	// Out is the output whose sound goes in (a device id, "" = default);
	// Mic the mic mixed in ("" = none, "default", or a device id).
	Out string
	Mic string
	// MaxGB: the folder's size before the oldest clips go (10 unless set);
	// Sound: a short sound when a clip is saved.
	MaxGB int
	Sound bool
	// Shots: the screenshot key works (glow.moe opened screenshots for the
	// account and the member wants it); ShotKey is that key (F9).
	Shots   bool
	ShotKey string
	// Toast: the note on screen in game (recording, clip saved).
	Toast bool
	// Kills: every kill is a clip too, not only the big plays (smallKill).
	Kills bool
	// Quality: "" (the game's own size, 60 FPS) or one of Qualities, down to
	// "720p30" (lighter for the PC and the disk). This PC's own, not synced.
	Quality string
	// OffGames: games nothing records in (Sam 12-15), each as a clip names
	// its game ("league", or a Steam game's own name, "Contagion").
	OffGames []string
	// ScreenGames: games whose window can't be recorded and whose whole screen
	// the member said is fine (window.go), named like OffGames.
	ScreenGames []string
}

// Under this much free on the clips drive (or temp, where the buffer is),
// nothing new records: a full drive breaks more than clips.
const (
	diskLowLib  = 5 << 30
	diskLowTemp = 1 << 30
	diskLowNote = "Your drive is almost full, so clips are paused. Free up some space and they start again."
)

// diskLowLocked looks at most every 30 seconds.
func (m *Manager) diskLowLocked() bool {
	if time.Since(m.diskAt) < 30*time.Second {
		return m.diskLow
	}
	m.diskAt = time.Now()
	lib, tmp := freeBytes(m.libraryDirLocked()), freeBytes(os.TempDir())
	low := (lib >= 0 && lib < diskLowLib) || (tmp >= 0 && tmp < diskLowTemp)
	if low != m.diskLow {
		applog.Printf("clips: drive low %v (clips %d MB free, temp %d MB)", low, lib>>20, tmp>>20)
	}
	m.diskLow = low
	return low
}

// offLocked: the game being played is one the member turned clips off for.
// A Roblox game can be off by its own name, or all of Roblox.
func (m *Manager) offLocked() bool {
	g, name := m.clipGameLocked(), m.clipNameLocked()
	for _, o := range m.set.OffGames {
		if strings.EqualFold(o, g) || strings.EqualFold(o, name) {
			return true
		}
	}
	return false
}

// Qualities are the picks for Settings.Quality: a height, "p" and the frame
// rate ("1440p120"), or for the game's own size the rate alone ("120"), with
// "" for its 60.
var Qualities = func() []string {
	out := []string{""}
	for _, h := range []string{"", "2160p", "1440p", "1080p", "720p"} {
		for _, f := range []string{"120", "60", "30"} {
			if h+f != "60" {
				out = append(out, h+f)
			}
		}
	}
	return out
}()

// qualityOf is a pick's height and frame rate (0: the game's own size, 60).
func qualityOf(q string) (height, fps int) {
	if !slices.Contains(Qualities, q) {
		return 0, 0
	}
	if h, f, ok := strings.Cut(q, "p"); ok {
		height, _ = strconv.Atoi(h)
		q = f
	}
	fps, _ = strconv.Atoi(q)
	return height, fps
}

// AudioDevice is a sound output or a mic, for the window's pickers.
type AudioDevice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

// soundPick is what the buffer records of sound.
type soundPick struct {
	game     bool
	out, mic string
}

// Clip is one saved clip, as the app lists it.
type Clip struct {
	ID      string  `json:"id"`             // file name without the extension
	Kind    string  `json:"kind,omitempty"` // "shot": a screenshot (.jpg alone)
	Title   string  `json:"title"`
	Game    string  `json:"game"`
	On      string  `json:"on,omitempty"` // "roblox": a game inside Roblox (onRoblox)
	At      int64   `json:"at"`           // when the moment happened, unix ms
	Seconds float64 `json:"seconds"`
	Bytes   int64   `json:"bytes"`
	Auto    bool    `json:"auto"`           // caught by the app, not the clip key
	Kill    bool    `json:"kill,omitempty"` // a single kill (smallKill)
	Fav     bool    `json:"fav,omitempty"`  // a favorite: never removed on its own
	// Posted: it's up on glow.moe (until Expires). Post: a post running, or
	// why the last one failed.
	Posted *Posted    `json:"posted,omitempty"`
	Post   *PostState `json:"post,omitempty"`
}

// State is what the app window shows.
type State struct {
	Supported bool   `json:"supported"` // this OS can record
	Allowed   bool   `json:"allowed"`   // glow.moe turned clips on for this account
	On        bool   `json:"on"`
	FFmpeg    bool   `json:"ffmpeg"`
	Recording bool   `json:"recording"`
	Starting  bool   `json:"starting"`
	Game      string `json:"game"`
	Encoder   string `json:"encoder"`
	Audio     bool   `json:"audio"` // game sound is in the buffer
	Saving    bool   `json:"saving"`
	Hotkey    string `json:"hotkey"`  // "" when the key couldn't be taken
	ShotKey   string `json:"shotKey"` // the screenshot key, "" when off or not taken
	Err       string `json:"err"`
	Dir       string `json:"dir"`
	Before    int    `json:"before"`
	After     int    `json:"after"`
	// What recording costs right now: CPU (share of the whole PC, percent)
	// and memory (MB) of ffmpeg and this app together. 0 while not recording.
	CPU   float64 `json:"cpu"`
	MemMB int     `json:"memMB"`
	// FFGet: ffmpeg is being fetched (or why it didn't come).
	FFGet FFmpegGet `json:"ffget"`
	// ClipGame is the game open now as its clips name it ("" none), Off
	// whether clips are off for it, DiskLow the drive being nearly full.
	ClipGame string `json:"clipGame"`
	Off      bool   `json:"off"`
	DiskLow  bool   `json:"diskLow"`
	// glow.moe paused recording for everyone, and its line about it.
	Paused    bool   `json:"paused"`
	PauseNote string `json:"pauseNote"`
	// Unable: this game's window can't be recorded, so nothing is. Screen: the
	// member lets this game's whole screen be recorded (window.go).
	Unable bool `json:"unable"`
	Screen bool `json:"screen"`
}

// recorder is the running buffer (record_windows.go; other systems have none).
type recorder interface {
	pid() int // ffmpeg's process, for what recording costs
	ringDir() string
	encoder() string
	audio() bool
	mic() bool // the mic is in the sound
	alive() bool
	errText() string
	detail() string // the end of ffmpeg's output, for the log
	stop()
}

type pendingSave struct {
	title  string
	game   string // the game's name or the app's key for it (clipGameLocked)
	source string // the app's key ("steam"), for the file name
	auto   bool
	at     time.Time // the first moment
	end    time.Time // keep recording until here
	first  time.Time // the clip starts here
	clean  bool      // the game was in front for all of it (auto.go)
	small  bool      // only single kills so far (smallKill)
	hold   time.Time // wait at least this long, for plays told about together
	chain  time.Time // the next kill in a row can still come until here (chain.go)
	apart  bool      // let go of while it waited, counted in saving already
}

// Manager owns the buffer and the saved clips. Safe from any goroutine.
type Manager struct {
	mu                   sync.Mutex
	allowed              bool
	paused               bool   // glow.moe stopped recording for everyone (Pause)
	pauseNote            string // its line about it
	set                  Settings
	game                 string
	live                 bool
	rec                  recorder
	encName              string     // the encoder that worked last time, tried first
	recAt                time.Time  // when rec started
	guard                crashGuard // what keeps crashing on this PC (fallback.go)
	noted                string     // the game the "Recording" note was shown for, once each
	stopAt               time.Time
	retryAt              time.Time
	diskAt               time.Time // last look at the free space (diskLowLocked)
	diskLow              bool
	pending              *pendingSave
	saving               int       // clips being written right now
	lastEnd              time.Time // where the last clip ended
	starting             bool      // a buffer is being started (startLocked)
	lastErr              string
	hotkey               string
	hotkeyOff            func()
	shotKey              string
	shotOff              func()
	shooting             bool                      // a screenshot is being saved (shot.go)
	lastName, lastSource string                    // the game before "" (filedLocked)
	gameName             string                    // the game's own name ("Contagion" for "steam"), Follow
	shotsOpen            bool                      // glow.moe opened screenshots for the account (AllowShots)
	rounds               map[string]map[int]string // VALORANT rounds put aside: match -> round -> id (rounds.go)
	ffget                FFmpegGet                 // ffmpeg being fetched for this PC (getffmpeg.go)
	ffgetAt              time.Time
	onSaved              func(Clip)
	posting              map[string]*PostState // clip id → its post in progress (post.go)
	cost                 costSample            // the last CPU reading, for the next one's difference
	session              int                   // clips saved since the game started (end-of-game notice)
	wasLive              bool
	onSession            func(n int)
	name                 string // glow.moe username, under the logo (post.go)
	// auto-post (auto.go): the front window's samples, the clips waiting for
	// the match to end, and the line to glow.moe.
	focus     []focusSample
	autoQueue []string
	autoTimer bool
	autoBusy  bool
	site      func() SiteCall
	// Posts that failed offline: glow.moe is being watched for (post.go).
	watchingOnline bool
	onBack         func(titles []string)
	onAuto         func(Clip)
	cur            *curMatch // the match on now (matches.go)
	// The game's window (window.go): which one, what the buffer records of it
	// (nil: the whole screen), and the game that can't be recorded that way.
	target proc.Target
	win    *proc.Window
	still  int    // tries in a row that gave no picture
	unable string // clipGameLocked it was said for
	black  string // the same, its window recorded black
}

// New makes a manager; nothing records until Allow, the setting and a game.
func New() *Manager { return &Manager{} }

// OnSaved is called (off the caller's goroutine) for each new clip.
func (m *Manager) OnSaved(fn func(Clip)) {
	m.mu.Lock()
	m.onSaved = fn
	m.mu.Unlock()
}

// AllowShots is glow.moe's switch for screenshots on this account.
func (m *Manager) AllowShots(on bool) {
	m.mu.Lock()
	same := m.shotsOpen == on
	m.shotsOpen = on
	m.mu.Unlock()
	if !same {
		m.apply()
	}
}

// Pause is glow.moe stopping the recorder for everyone for now (clips under
// maintenance), with its line about it. Nothing records and the keys go back
// to the game; the saved clips stay.
func (m *Manager) Pause(on bool, note string) {
	m.mu.Lock()
	same := m.paused == on
	m.paused, m.pauseNote = on, strings.TrimSpace(note)
	m.mu.Unlock()
	if !same {
		applog.Printf("clips: paused by glow.moe: %v", on)
		m.apply()
	}
}

// openLocked: clips are open to this account and not paused.
func (m *Manager) openLocked() bool { return m.allowed && !m.paused }

// Allow is glow.moe's switch for this account (owner only while it's new).
func (m *Manager) Allow(on bool) {
	m.mu.Lock()
	m.allowed = on
	m.mu.Unlock()
	m.apply()
}

// SetSettings applies the member's settings.
func (m *Manager) SetSettings(s Settings) {
	if s.Before < 5 {
		s.Before = 5
	}
	if s.Before > 40 {
		s.Before = 40
	}
	if s.After < 2 {
		s.After = 2
	}
	if s.After > 15 {
		s.After = 15
	}
	if _, _, name, ok := ParseKey(s.Key); ok {
		s.Key = name
	} else {
		s.Key = DefaultKey
	}
	if _, _, name, ok := ParseKey(s.ShotKey); ok && name != s.Key {
		s.ShotKey = name
	} else if s.Key != DefaultShotKey {
		s.ShotKey = DefaultShotKey
	} else {
		s.ShotKey = "F10" // the clip key took F9
	}
	if s.KeySec < 5 || s.KeySec > 60 {
		s.KeySec = 15
	}
	if s.MaxGB <= 0 {
		s.MaxGB = keepBytes >> 30
	}
	if s.AutoPerDay <= 0 {
		s.AutoPerDay = defaultDaily
	}
	if s.AutoPerDay > 5 {
		s.AutoPerDay = 5 // glow.moe takes 5 a day at most
	}
	m.mu.Lock()
	// A new clip key: let go of the old one, apply takes the new.
	if m.hotkeyOff != nil && m.set.Key != s.Key {
		m.hotkeyOff()
		m.hotkeyOff, m.hotkey = nil, ""
	}
	if m.shotOff != nil && m.set.ShotKey != s.ShotKey {
		m.shotOff()
		m.shotOff, m.shotKey = nil, ""
	}
	// Sound changes need a new buffer; it starts again on the next apply.
	if m.set.Audio != s.Audio || m.set.Out != s.Out || m.set.Mic != s.Mic || m.set.Quality != s.Quality {
		m.guard = crashGuard{} // the member changed something: everything gets its try again
		if m.rec != nil && m.pending == nil && m.saving == 0 {
			m.rec.stop()
			m.rec = nil
		}
	}
	m.set = s
	// The whole screen allowed or not any more: the buffer changes over.
	if m.rec != nil && m.live && (m.win == nil) != m.screenOKLocked() && m.pending == nil && m.saving == 0 {
		m.rec.stop()
		m.rec, m.retryAt = nil, time.Time{}
	}
	if m.unable != "" && m.screenOKLocked() {
		m.retryAt = time.Time{}
	}
	m.mu.Unlock()
	m.apply()
}

// Game is told what the app is reading, on every status change. The buffer
// runs while a game is live and the member has clips on.
func (m *Manager) Game(game string, live bool) {
	m.mu.Lock()
	m.game, m.live = game, live && Recordable(game)
	m.live = m.live && !m.offLocked()
	m.mu.Unlock()
	m.apply()
}

// Follow is Allow and Game at once (the app's status, every tick). name is
// the game's own name when the key alone doesn't say it ("steam" is any
// Steam game: Contagion, Elden Ring...).
func (m *Manager) Follow(allowed bool, game, name string, live bool) {
	m.mu.Lock()
	m.allowed = allowed
	if m.game != "" {
		m.lastName, m.lastSource = m.clipNameLocked(), m.game
	}
	m.game, m.gameName = game, strings.TrimSpace(name)
	m.live = live && Recordable(game) && !m.offLocked()
	if !m.live {
		m.autoSoonLocked() // the match is over: auto-post can look
	}
	// The game ended: say what it caught, once (never mid-match).
	var told func(int)
	n := 0
	if m.wasLive && !m.live && m.session > 0 {
		told, n = m.onSession, m.session
		m.session = 0
	}
	if m.live && !m.wasLive {
		m.session = 0
	}
	m.wasLive = m.live
	m.mu.Unlock()
	if told != nil {
		go told(n)
	}
	m.apply()
}

// OnSession is told, when a game ends, how many clips it caught.
func (m *Manager) OnSession(fn func(n int)) {
	m.mu.Lock()
	m.onSession = fn
	m.mu.Unlock()
}

// Recordable is the games worth a buffer: things played, not anime or music.
func Recordable(game string) bool {
	switch game {
	case "", "anime", "manga", "music":
		return false
	}
	return true
}

// autoGames are the games the app catches big plays in by itself (penta,
// ace, Victory Royale, Beyond Godlike: orchestrator/moments.go).
var autoGames = map[string]bool{"league": true, "cs2": true, "fortnite": true, "dota2": true, "valorant": true}

// recordingNote is the note when the buffer starts: in a game with auto
// clips it says the big plays save themselves; elsewhere, which key saves.
func recordingNote(key, game, hotkey string) (title, line string) {
	name := GameName(game)
	if autoGames[key] {
		return "Auto clips are on", "Big plays in " + name + " save themselves"
	}
	if hotkey != "" {
		return "Recording", hotkey + " saves a clip · " + name
	}
	return "Recording", name
}

// clipGameLocked is the game a clip is saved under: the app's key for the
// games it reads itself ("league"), else the game's own name ("Contagion",
// not "steam").
func (m *Manager) clipGameLocked() string {
	if GameLabel(m.game) == "" && m.gameName != "" {
		return m.gameName
	}
	return m.game
}

// Since is when the buffer running now started (zero: none is).
func (m *Manager) Since() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rec == nil {
		return time.Time{}
	}
	return m.recAt
}

// filedLocked is the game a clip saved now goes under, and the app's key for
// it. Between two games (the buffer runs a little longer) that's the last one.
func (m *Manager) filedLocked() (name, source string) {
	if m.game == "" {
		return m.lastName, m.lastSource
	}
	return m.clipNameLocked(), m.game
}

// clipNameLocked is what a clip is filed under: clipGameLocked, but a Roblox
// game goes by its own name ("Blox Fruits"). The switches (off, whole screen)
// stay on "roblox": the window is Roblox's in all of them.
func (m *Manager) clipNameLocked() string {
	if m.game == "roblox" {
		if n := experienceName(m.gameName); n != "" && !strings.EqualFold(n, "roblox") {
			return n
		}
	}
	return m.clipGameLocked()
}

// experienceName is a Roblox game's name without the update it wears up front
// and changes every week: "[UPD 12] Blox Fruits" -> "Blox Fruits". The same as
// glow.moe's cleanGameTitle, minus the emoji.
func experienceName(s string) string {
	s = strings.TrimSpace(s)
	for {
		cut := strings.TrimLeftFunc(s, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("[(【+$#", r)
		})
		m := experienceTag.FindString(cut)
		if m == "" {
			s = cut
			break
		}
		s = cut[len(m):]
	}
	s = strings.TrimRightFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.Is(unicode.So, r) || r == 0xFE0F || r == 0x200D
	})
	if n := []rune(s); len(n) > 60 {
		s = strings.TrimSpace(string(n[:60]))
	}
	return s
}

var experienceTag = regexp.MustCompile(`^(?:\[[^\]]{1,24}\]|\([^)]{1,24}\)|【[^】]{1,24}】)`)

// A win's clip: more of the fight that won it, little of the end screen.
const (
	winBefore = 30 * time.Second
	winAfter  = 3 * time.Second
)

// isWin: a match won (VICTORY as Ahri), not Fortnite's Victory Royale (which
// keeps the member's own seconds).
func isWin(title string) bool {
	t := strings.ToUpper(strings.TrimSpace(title))
	return strings.HasPrefix(t, "VICTORY") && !strings.HasPrefix(t, "VICTORY ROYALE")
}

// holdFor: plays told about late (MomentAt) come several at once, their
// seconds already over; the first waits this long for the rest to join it.
const holdFor = time.Second

// killLead is the least a single kill's clip keeps before the kill.
const killLead = 8 * time.Second

// Moment saves a clip around a big play the app caught.
func (m *Manager) Moment(title string) { m.save(title, true, time.Now()) }

// MomentAt is a play the game told about late: at is when it happened.
func (m *Manager) MomentAt(title string, at time.Time) { m.save(title, true, at) }

// SaveNow saves the last seconds right away (the clip key, or the window).
func (m *Manager) SaveNow() bool { return m.save("", false, time.Now()) }

func (m *Manager) save(title string, auto bool, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rec == nil || !m.rec.alive() {
		return false
	}
	if m.diskLowLocked() {
		m.lastErr = diskLowNote
		return false
	}
	small := auto && smallKill(title)
	if small && !m.set.Kills {
		return false
	}
	after := time.Duration(m.set.After) * time.Second
	if !auto {
		after = 2 * time.Second
	}
	win := auto && isWin(title)
	if win && after > winAfter {
		after = winAfter // the game's end screen comes, then the game goes
	}
	if p := m.pending; p != nil && m.apartLocked(p, title, auto, now, after) {
		p.apart = true
		m.saving++
		m.lastEnd = p.end
		m.pending = nil // its finish writes it now
	}
	// "Got it": a short sound the moment a clip starts (asked for or caught).
	// A single kill saves without a word; the bigger play it turns into speaks.
	fresh := !small && (m.pending == nil || m.pending.small)
	if m.set.Sound && fresh {
		go clickSound()
	}
	if m.set.Toast && fresh {
		if auto {
			go showToast("Clipped", strings.TrimSpace(title+" · saved to your clips"))
		} else {
			go showToast("Clip saved", fmt.Sprintf("The last %d seconds, in your clips", m.set.KeySec))
		}
	}
	if p := m.pending; p != nil {
		// Another moment while the last one is still being recorded: one clip
		// that runs to the end of both, as long as it stays under a minute.
		if end := now.Add(after); end.Sub(p.first) <= maxClipSec*time.Second && end.After(p.end) {
			p.end = end
		}
		// The bigger play names the clip (a triple that became a penta).
		// A single kill doesn't rename the member's own clip (the key).
		if auto && !(small && !p.auto) && (!p.auto || momentScore(title) > momentScore(p.title)) {
			p.title, p.auto = title, true
			if end := now.Add(after); !small && end.After(p.end) {
				// A long run of kills filled the minute: the play itself is what
				// stays whole, the start goes.
				p.end, p.first = end, end.Add(-maxClipSec*time.Second)
			}
		}
		if p.small && !small {
			p.small = false
			if !auto {
				p.title, p.auto = "", false // the clip key: the member's own clip
			}
			// The lead-up a single kill's clip leaves out (below).
			lead := p.at.Add(-time.Duration(m.set.Before) * time.Second)
			if lead.Before(p.first) && p.end.Sub(lead) <= maxClipSec*time.Second {
				p.first = lead
			}
		}
		m.chainLocked(p, title, now)
		return true
	}
	before := time.Duration(m.set.Before) * time.Second
	if !auto {
		before = time.Duration(m.set.KeySec) * time.Second // the clip key's own length
	}
	if win && before < winBefore {
		before = winBefore // the last fight, not only the end
	}
	first := now.Add(-before)
	if small {
		// Kills close together: don't save the last clip's seconds again.
		if from := m.lastEnd.Add(-3 * time.Second); from.After(first) {
			first = from
			if lead := now.Add(-killLead); first.After(lead) {
				first = lead
			}
		}
	}
	name, source := m.filedLocked()
	m.pending = &pendingSave{title: title, game: name, source: source, auto: auto, at: now, end: now.Add(after), first: first, small: small, hold: time.Now().Add(holdFor)}
	m.chainLocked(m.pending, title, now)
	go m.finish(m.rec, m.pending)
	return true
}

// finish waits out the seconds after the moment, then writes the clip.
func (m *Manager) finish(rec recorder, p *pendingSave) {
	for {
		m.mu.Lock()
		wait := max(time.Until(p.end), time.Until(p.hold))
		if m.live && !p.apart {
			wait = max(wait, time.Until(p.chain))
		}
		if wait <= 0 || !rec.alive() {
			break // still locked: nothing joins it past this point
		}
		m.mu.Unlock()
		time.Sleep(min(wait, 300*time.Millisecond))
	}
	if !p.apart {
		m.pending = nil
		m.lastEnd = p.end
		m.saving++
	}
	dir := m.libraryDirLocked()
	p.clean = cleanSpan(m.focus, p.first, p.end, p.at)
	m.mu.Unlock()

	clip, err := writeClip(rec.ringDir(), dir, *p)
	m.mu.Lock()
	m.saving--
	if err != nil {
		m.lastErr = "Couldn't save the clip: " + err.Error()
		applog.Printf("clips: save failed: %v", err)
	} else {
		m.lastErr = ""
		applog.Printf("clips: saved %s (%.0fs, %d bytes)", clip.ID, clip.Seconds, clip.Bytes)
	}
	cb := m.onSaved
	maxBytes := int64(m.set.MaxGB) << 30
	if err == nil && !p.small {
		m.session++ // for the end-of-game notice (Follow); single kills alone don't open it
	}
	if err == nil && p.auto && p.clean && m.set.AutoPost && momentScore(p.title) >= autoMin {
		m.autoQueue = append(m.autoQueue, clip.ID)
		if !m.live {
			m.autoSoonLocked()
		}
	}
	m.mu.Unlock()
	m.apply() // a stop held back for this save can go now
	if err == nil {
		prune(dir, maxBytes)
		if cb != nil {
			cb(clip)
		}
	}
}

// apply starts or stops the buffer to match the settings and the game.
func (m *Manager) apply() {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := m.openLocked() && m.set.On && Supported()
	m.applyHotkeyLocked(want && m.set.Hotkey)
	m.applyShotKeyLocked(want && m.set.Shots && m.shotsOpen)
	if !want {
		m.stopLocked()
		return
	}
	// Clips are on and this PC has no ffmpeg: fetch it once (getffmpeg.go).
	if !m.ffget.Busy && FindFFmpeg() == "" {
		go m.GetFFmpeg(false)
	}
	if m.rec != nil && !m.rec.alive() {
		if m.pending != nil || m.saving > 0 {
			return // a clip still needs its pieces; finish comes back here
		}
		// ffmpeg went away (the game took the GPU, a driver reset): note it and
		// try again in a bit.
		if m.win != nil {
			if _, open := proc.WindowNow(m.win.HWND); !open {
				// The game closed its window (it quit, or changed how it draws).
				applog.Printf("clips: buffer off, the game's window closed")
				m.rec.stop()
				m.rec = nil
				m.retryAt = time.Now().Add(windowRetry)
				return
			}
		}
		if e := m.rec.errText(); e != "" {
			m.lastErr = e
		}
		why, enc, lived := m.rec.detail(), m.rec.encoder(), time.Since(m.recAt)
		muted := m.guard.mute
		wait := m.guard.died(enc, m.rec.audio(), m.rec.mic(), lived, why)
		applog.Printf("clips: the recorder stopped by itself after %s (%s, audio %v, mic %v), again in %s: %s", lived.Round(time.Second), enc, m.rec.audio(), m.rec.mic(), wait, why)
		if m.guard.mute && !muted {
			m.encName = "" // it wasn't the encoders: back to the first that works, not the CPU
		}
		m.rec.stop()
		m.rec = nil
		m.retryAt = time.Now().Add(wait)
	}
	if m.live {
		m.stopAt = time.Time{}
		if m.rec == nil && time.Now().After(m.retryAt) {
			if m.diskLowLocked() {
				m.lastErr = diskLowNote
				return
			}
			if m.lastErr == diskLowNote {
				m.lastErr = ""
			}
			m.startLocked()
		}
		return
	}
	if m.rec == nil {
		m.noted = "" // the game is over: the next one gets its note
		m.unable, m.black, m.still = "", "", 0
		return
	}
	if m.stopAt.IsZero() {
		m.stopAt = time.Now().Add(stopGrace)
		time.AfterFunc(stopGrace+time.Second, m.apply)
		return
	}
	if time.Now().After(m.stopAt) && m.pending == nil && m.saving == 0 {
		m.stopLocked()
	}
}

// startLocked starts the buffer off the caller's goroutine: trying the
// encoders takes a second or more, and the caller is the app's game loop.
func (m *Manager) startLocked() {
	if m.starting {
		return
	}
	ff := FindFFmpeg()
	if ff == "" {
		m.lastErr = "ffmpeg isn't installed"
		m.retryAt = time.Now().Add(time.Minute)
		return
	}
	screen, target := m.screenOKLocked(), m.target
	game := m.clipGameLocked()
	if !screen && m.black == game {
		return // its window is black: nothing to try again until the member says so
	}
	m.starting = true
	prefer, audio, quality := m.encName, soundPick{game: m.set.Audio, out: m.set.Out, mic: m.set.Mic}, m.set.Quality
	if m.guard.mute {
		audio.game, audio.mic = false, ""
	}
	if m.guard.noMic {
		audio.mic = ""
	}
	skip := map[string]bool{}
	for k := range m.guard.bad {
		skip[k] = true
	}
	go func() {
		var win *proc.Window
		if !screen {
			w, ok := proc.GameWindow(target)
			if !ok || w.Min {
				// No window yet, or it's minimized: nothing to record. Quietly
				// again in a moment.
				m.mu.Lock()
				m.starting = false
				m.retryAt = time.Now().Add(windowRetry)
				m.mu.Unlock()
				return
			}
			win = &w
		}
		rec, err := startRecorder(ff, prefer, skip, audio, quality, win)
		m.mu.Lock()
		m.starting = false
		if err != nil && win != nil && !isLocked(err) && m.live {
			// Only this window: never the whole screen instead without a yes.
			m.retryAt = time.Now().Add(windowRetry)
			if errors.Is(err, errStill) {
				if pid, _ := sampleFocus(); pid == win.PID {
					m.still++ // in front and still nothing
				}
				if m.still < stillTries {
					m.mu.Unlock()
					return
				}
			}
			if _, open := proc.WindowNow(win.HWND); open {
				m.retryAt = time.Now().Add(time.Minute)
				m.unableLocked(err.Error())
			}
			m.mu.Unlock()
			return
		}
		if err != nil {
			m.lastErr = err.Error()
			m.retryAt = time.Now().Add(time.Minute)
			m.mu.Unlock()
			applog.Printf("clips: buffer didn't start: %v", err)
			return
		}
		// The game ended, or clips went off, while it was starting.
		if !m.openLocked() || !m.set.On || !m.live {
			m.mu.Unlock()
			rec.stop()
			return
		}
		m.rec, m.recAt, m.win = rec, time.Now(), win
		m.unable, m.still = "", 0
		m.focus = nil
		// Once a game, not each time the recorder has to start again.
		if g := m.clipGameLocked(); m.set.Toast && m.noted != g {
			m.noted = g
			go showToast(recordingNote(m.game, m.clipNameLocked(), m.hotkey))
		}
		go m.watchFocus(rec)
		if win != nil {
			go m.watchBlack(rec, *win)
		}
		// The CPU is never the first to be tried next time: the graphics card
		// may only have been busy.
		m.encName = rec.encoder()
		if m.encName == cpuEncoder {
			m.encName = ""
		}
		m.lastErr = ""
		if m.guard.mute {
			m.lastErr = "Recording without sound: the sound kept stopping the recorder"
		} else if m.guard.noMic {
			m.lastErr = "Recording without your mic: it kept stopping the recorder"
		} else if (audio.game || audio.mic != "") && !rec.audio() {
			m.lastErr = "Recording without sound: this PC's sound couldn't be recorded"
		}
		key := m.game
		m.mu.Unlock()
		what := "whole screen"
		if win != nil {
			what = fmt.Sprintf("window %dx%d", win.W, win.H)
		}
		applog.Printf("clips: buffer on (%s, audio %v, %s) for %s", rec.encoder(), rec.audio(), what, key)
	}()
}

func (m *Manager) stopLocked() {
	m.stopAt = time.Time{}
	if m.rec == nil || m.pending != nil || m.saving > 0 {
		return
	}
	m.rec.stop()
	m.rec = nil
	applog.Printf("clips: buffer off")
}

// applyShotKeyLocked takes or lets go of the screenshot key.
func (m *Manager) applyShotKeyLocked(want bool) {
	if want && m.shotOff == nil {
		key := m.set.ShotKey
		if key == "" {
			key = DefaultShotKey
		}
		off, name, err := registerHotkey(key, func() { m.Shot() })
		if err != nil {
			m.shotKey = ""
			m.shotOff = func() {}
			applog.Printf("clips: screenshot key not taken: %v", err)
			return
		}
		m.shotKey, m.shotOff = name, off
	}
	if !want && m.shotOff != nil {
		m.shotOff()
		m.shotOff, m.shotKey = nil, ""
	}
}

func (m *Manager) applyHotkeyLocked(want bool) {
	if want && m.hotkeyOff == nil {
		off, name, err := registerHotkey(m.set.Key, func() { m.SaveNow() })
		if err != nil {
			m.hotkey = ""
			m.hotkeyOff = func() {} // don't retry every status tick
			applog.Printf("clips: clip key not taken: %v", err)
			return
		}
		m.hotkey, m.hotkeyOff = name, off
	}
	if !want && m.hotkeyOff != nil {
		m.hotkeyOff()
		m.hotkeyOff, m.hotkey = nil, ""
	}
}

// Close stops everything (the app is quitting).
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hotkeyOff != nil {
		m.hotkeyOff()
		m.hotkeyOff = nil
	}
	if m.shotOff != nil {
		m.shotOff()
		m.shotOff = nil
	}
	if m.rec != nil {
		m.rec.stop()
		// The app is going away: take the buffer with it now, not later.
		for i := 0; i < 20; i++ {
			if err := os.RemoveAll(m.rec.ringDir()); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		m.rec = nil
	}
}

// State is a copy of what the window shows.
func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := State{
		Supported: Supported(), Allowed: m.allowed, On: m.set.On, Game: m.game, Starting: m.starting,
		Saving: m.saving > 0 || (m.pending != nil && time.Now().Before(m.pending.end)), Hotkey: m.hotkey, ShotKey: m.shotKey, Err: m.lastErr,
		Dir: m.libraryDirLocked(), Before: m.set.Before, After: m.set.After, FFGet: m.ffget,
		DiskLow: m.diskLow, Paused: m.paused, PauseNote: m.pauseNote,
	}
	if Recordable(m.game) {
		s.ClipGame, s.Off = m.clipGameLocked(), m.offLocked()
		s.Unable, s.Screen = m.live && m.unable != "" && m.unable == s.ClipGame, m.screenOKLocked()
	}
	s.FFmpeg = s.Supported && FindFFmpeg() != ""
	if m.rec != nil && m.rec.alive() {
		s.Recording, s.Encoder, s.Audio = true, m.rec.encoder(), m.rec.audio()
		s.CPU, s.MemMB = m.costLocked(m.rec.pid())
	}
	return s
}

func (m *Manager) libraryDirLocked() string {
	if m.set.Dir != "" {
		return m.set.Dir
	}
	return DefaultDir()
}

// LibraryDir is where the clips are.
func (m *Manager) LibraryDir() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.libraryDirLocked()
}

// List is the saved clips, newest first, with any post running.
func (m *Manager) List() []Clip {
	all := list(m.LibraryDir())
	states := m.postStates()
	for i := range all {
		if st, ok := states[all[i].ID]; ok {
			all[i].Post = &st
		}
	}
	return all
}

// Path is a clip's video (ext "mp4") or picture (ext "jpg"), only for a clip
// that's in the library.
func (m *Manager) Path(id, ext string) (string, bool) {
	if !validID(id) || (ext != "mp4" && ext != "jpg") {
		return "", false
	}
	dir := m.LibraryDir()
	meta, ok := readMeta(dir, id)
	if !ok {
		return "", false
	}
	p := thumbFile(dir, id, meta.Kind)
	if ext == "mp4" {
		if meta.Kind == "shot" {
			return "", false
		}
		p = mediaFile(dir, id, "")
	}
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	return p, true
}

// Delete removes a clip and its sidecars.
func (m *Manager) Delete(id string) bool {
	if !validID(id) {
		return false
	}
	dir := m.LibraryDir()
	if _, err := os.Stat(metaFile(dir, id)); err != nil {
		return false // only clips this app made
	}
	removeClipFiles(dir, id)
	return true
}

// SetFav makes a clip or a screenshot a favorite, or not any more.
func (m *Manager) SetFav(id string, on bool) bool {
	if !validID(id) {
		return false
	}
	dir := m.LibraryDir()
	metaMu.Lock()
	defer metaMu.Unlock()
	meta, ok := readMeta(dir, id)
	if !ok {
		return false
	}
	meta.Fav = on
	return saveMeta(dir, id, meta) == nil
}

func validID(id string) bool {
	return id != "" && !strings.ContainsAny(id, `/\:*?"<>|`) && !strings.Contains(id, "..")
}

// The default folder's name (Sam 12-15), and the one the first builds used.
const (
	defaultFolder = "glow-live-clips"
	oldFolder     = "Glow L!VE Clips"
)

// defaultIn is the default folder inside Videos. Clips saved by the first
// builds under the old name move over once, so none go missing.
func defaultIn(videos string) string {
	dir := filepath.Join(videos, defaultFolder)
	old := filepath.Join(videos, oldFolder)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if st, err := os.Stat(old); err == nil && st.IsDir() {
			_ = os.Rename(old, dir)
		}
	}
	return dir
}

// ── ffmpeg ──

// FindFFmpeg is the ffmpeg the app uses: one next to the app or in its
// settings folder, else the one on PATH. "" when there is none.
func FindFFmpeg() string {
	name := "ffmpeg"
	if exeSuffix != "" {
		name += exeSuffix
	}
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	if base, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, filepath.Join(base, "glow-collector", "ffmpeg"))
	}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	// Someone's own ffmpeg only when it can record a window; else the app gets
	// the one it knows (getffmpeg.go).
	if p, err := exec.LookPath("ffmpeg"); err == nil && grabsWindows(p) {
		return p
	}
	return ""
}

// ── writing a clip ──

type segFile struct {
	path string
	mod  time.Time
	size int64
}

func ringFiles(dir string) []segFile {
	ents, _ := os.ReadDir(dir)
	var out []segFile
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ts") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() == 0 {
			continue
		}
		out = append(out, segFile{path: filepath.Join(dir, e.Name()), mod: info.ModTime(), size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mod.Before(out[j].mod) })
	return out
}

// pickSegments is the buffer pieces that cover from..to, oldest first. A piece
// ends at its file time and starts where the one before it ended. ready is
// false while the newest piece, still being written, holds part of the span.
func pickSegments(files []segFile, from, to time.Time) (picked []segFile, start time.Time, ready bool) {
	if len(files) == 0 {
		return nil, time.Time{}, false
	}
	n := len(files)
	ends := pieceEnds(files)
	newestStart := files[n-1].mod.Add(-segSeconds * time.Second)
	if n > 1 {
		newestStart = ends[n-2]
	}
	if newestStart.Before(to) {
		return nil, time.Time{}, false // the piece holding the end is still open
	}
	for i := 0; i < n-1; i++ {
		begin := ends[i].Add(-segSeconds * time.Second)
		if i > 0 {
			begin = ends[i-1]
		}
		if ends[i].After(from) && begin.Before(to) {
			if len(picked) == 0 {
				start = begin
			}
			picked = append(picked, files[i])
		}
	}
	return picked, start, len(picked) > 0
}

// pieceEnds is when each piece's picture ends: its file time, except for the
// ones a window that stood still (minimized) wrote all at once when it moved
// again. Those are full pieces, so they count back from the one after them.
func pieceEnds(files []segFile) []time.Time {
	ends := make([]time.Time, len(files))
	for i := len(files) - 1; i >= 0; i-- {
		ends[i] = files[i].mod
		// The newest is still being written: its time says nothing yet.
		if i < len(files)-2 && ends[i+1].Sub(ends[i]) < segSeconds*time.Second*95/100 {
			ends[i] = ends[i+1].Add(-segSeconds * time.Second)
		}
	}
	return ends
}

type clipMeta struct {
	// Kind "shot": a screenshot, <id>.jpg alone (shot.go); "" a clip.
	Kind    string  `json:"kind,omitempty"`
	Title   string  `json:"title"`
	Game    string  `json:"game"`
	At      int64   `json:"at"`
	Seconds float64 `json:"seconds"`
	Auto    bool    `json:"auto"`
	// Offset is where in the clip the moment is, in seconds (the picture).
	Offset float64 `json:"offset"`
	// Posted: where it went up on glow.moe (post.go).
	Posted *Posted `json:"posted,omitempty"`
	// Clean: the game was in front, filling the screen, the whole time
	// (auto-post sends only these).
	Clean bool `json:"clean,omitempty"`
	// Fav: the member's favorite. Nothing but the member removes it (prune).
	Fav bool `json:"fav,omitempty"`
}

func writeClip(ring, dir string, p pendingSave) (Clip, error) {
	var picked []segFile
	var start time.Time
	began := time.Now()
	deadline := began.Add(15 * time.Second)
	for {
		var ready bool
		picked, start, ready = pickSegments(ringFiles(ring), p.first, p.end)
		if ready {
			break
		}
		if files := ringFiles(ring); len(files) > 1 && time.Since(began) > 3*segSeconds*time.Second && time.Since(files[len(files)-2].mod) > 3*segSeconds*time.Second {
			// The window stands still (minimized): the open piece won't close, so
			// the clip ends with the last one that did.
			if picked, start, ready = pickSegments(files, p.first, files[len(files)-2].mod); ready {
				break
			}
		}
		if time.Now().After(deadline) {
			return Clip{}, errors.New("the buffer has nothing for that moment")
		}
		time.Sleep(400 * time.Millisecond)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Clip{}, err
	}
	if err := ensureSideDir(dir); err != nil {
		return Clip{}, err
	}
	// Copy the pieces first: the buffer keeps writing while ffmpeg joins them.
	work, err := os.MkdirTemp("", "glow-clip-")
	if err != nil {
		return Clip{}, err
	}
	defer os.RemoveAll(work)
	var list strings.Builder
	for i, f := range picked {
		dst := filepath.Join(work, fmt.Sprintf("%03d.ts", i))
		if err := copyFile(f.path, dst); err != nil {
			return Clip{}, err
		}
		fmt.Fprintf(&list, "file '%s'\n", filepath.ToSlash(dst))
	}
	listPath := filepath.Join(work, "list.txt")
	if err := os.WriteFile(listPath, []byte(list.String()), 0o644); err != nil {
		return Clip{}, err
	}

	id := clipID(p, dir)
	out := filepath.Join(dir, id+".mp4")
	ff := FindFFmpeg()
	if ff == "" {
		return Clip{}, errors.New("ffmpeg isn't installed")
	}
	if b, err := run(ff, "-hide_banner", "-loglevel", "error", "-y", "-f", "concat", "-safe", "0", "-i", listPath,
		"-c", "copy", "-movflags", "+faststart", out); err != nil {
		_ = os.Remove(out)
		return Clip{}, fmt.Errorf("%v: %s", err, lastLine(b))
	}
	seconds := float64(0)
	if ends := pieceEnds(picked); len(ends) > 0 {
		seconds = ends[len(ends)-1].Sub(start).Seconds()
	}
	offset := p.at.Sub(start).Seconds()
	if offset < 0 || offset > seconds {
		offset = seconds / 2
	}
	_, _ = run(ff, "-hide_banner", "-loglevel", "error", "-y", "-ss", fmt.Sprintf("%.2f", offset), "-i", out,
		"-frames:v", "1", "-vf", "scale=480:-2", "-q:v", "4", thumbFile(dir, id, ""))

	title := p.title
	if title == "" {
		title = "Clip"
	}
	meta := clipMeta{Title: title, Game: p.game, At: p.at.UnixMilli(), Seconds: seconds, Auto: p.auto, Offset: offset, Clean: p.clean}
	b, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(metaFile(dir, id), b, 0o644); err != nil {
		return Clip{}, err
	}
	var size int64
	if st, err := os.Stat(out); err == nil {
		size = st.Size()
	}
	return Clip{ID: id, Title: title, Game: p.game, At: meta.At, Seconds: seconds, Bytes: size, Auto: p.auto, Kill: p.small}, nil
}

// clipID names the file after the time and the moment, and never reuses one.
// The game comes first (Sam 12-15), a Steam game with _Steam:
// "Contagion_Steam_2026-12-15_16-17-10", "League_2026-12-15_20-01-02_PENTAKILL",
// "Contagion_Steam_2026-12-15_16-20-00_Screenshot".
func clipID(p pendingSave, dir string) string {
	var parts []string
	if g := fileGame(p); g != "" {
		parts = append(parts, g)
	}
	parts = append(parts, p.at.Format("2006-01-02_15-04-05"))
	if t := underscored(safeName(p.title)); t != "" && t != "Clip" {
		parts = append(parts, t)
	}
	name := strings.Join(parts, "_")
	id := name
	for i := 2; ; i++ {
		_, v := os.Stat(filepath.Join(dir, id+".mp4"))
		_, s := os.Stat(filepath.Join(dir, id+".jpg"))
		_, j := os.Stat(metaFile(dir, id))
		if os.IsNotExist(v) && os.IsNotExist(s) && os.IsNotExist(j) {
			return id
		}
		id = fmt.Sprintf("%s_%d", name, i)
	}
}

// fileGame is the game for a file name: the app's short name for the games
// it reads ("League"), else the game's own name, with where it's from.
func fileGame(p pendingSave) string {
	if l := GameLabel(p.game); l != "" {
		return underscored(l)
	}
	if p.game == "" || p.game == "steam" || p.game == "pc" {
		return ""
	}
	g := underscored(safeName(p.game))
	if g != "" && p.source == "steam" {
		g += "_Steam"
	}
	if g != "" && p.source == "roblox" {
		g += "_Roblox"
	}
	return g
}

// onRoblox: the clip is of a game inside Roblox, which its file name says
// (fileGame). Those have any name, a real game's too ("League of Legends:
// Wreck the Nexus"), so wherever the game shows, Roblox does.
func onRoblox(id string) bool {
	return strings.Contains(id, "_Roblox_20") || strings.HasPrefix(id, "Roblox_20")
}

// postedGame is the game's name for glow.
func postedGame(id, game string) string {
	name := GameName(game)
	if onRoblox(id) && name != "Roblox" {
		name += " (Roblox)"
	}
	return name
}

// underscored: "Baldur's Gate 3" -> "Baldurs_Gate_3", for a file name.
func underscored(s string) string {
	var b strings.Builder
	gap := false
	for _, r := range s {
		switch {
		case r == ' ' || r == '-' || r == '_':
			gap = b.Len() > 0
		case r == '\'' || r == '’' || r == ',' || r == '!' || r == '.':
		default:
			if gap {
				b.WriteByte('_')
				gap = false
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 32 {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(strings.Trim(s, "."))
	if r := []rune(s); len(r) > 60 {
		s = strings.TrimSpace(string(r[:60]))
	}
	return s
}

// GameLabel names a game for a clip made with the clip key.
func GameLabel(game string) string {
	switch game {
	case "league":
		return "League"
	case "tft":
		return "TFT"
	case "cs2":
		return "CS2"
	case "valorant":
		return "VALORANT"
	case "fortnite":
		return "Fortnite"
	case "dota2":
		return "Dota 2"
	case "forza":
		return "Forza"
	case "roblox":
		return "Roblox"
	case "splitcraft":
		return "SplitCraft"
	}
	return ""
}

func list(dir string) []Clip {
	ents, _ := os.ReadDir(dir)
	moveOldSidecars(dir, ents)
	side, _ := os.ReadDir(filepath.Join(dir, sideDir))
	var out []Clip
	for _, e := range side {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		b, err := os.ReadFile(filepath.Join(dir, sideDir, name))
		if err != nil {
			continue
		}
		var meta clipMeta
		if json.Unmarshal(b, &meta) != nil {
			continue
		}
		st, err := os.Stat(mediaFile(dir, id, meta.Kind))
		if err != nil {
			continue
		}
		posted := meta.Posted
		if posted != nil && posted.Expires <= time.Now().UnixMilli() {
			posted = nil // its 30 days on glow.moe are over
		}
		on := ""
		if onRoblox(id) {
			on = "roblox"
		}
		out = append(out, Clip{ID: id, Kind: meta.Kind, Title: meta.Title, Game: meta.Game, On: on, At: meta.At, Seconds: meta.Seconds, Bytes: st.Size(), Auto: meta.Auto, Kill: meta.Auto && smallKill(meta.Title), Fav: meta.Fav, Posted: posted})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out
}

// prune drops clips past keepClips or maxBytes (keepBytes when 0): the
// oldest ones never posted first, then the oldest posted. Only clips this
// app made (they have the .json beside them) are ever removed. Favorites are
// never removed and don't count toward either limit: a folder full of them
// would otherwise push every new clip out.
func prune(dir string, maxBytes int64) {
	if maxBytes <= 0 {
		maxBytes = keepBytes
	}
	var all []Clip // newest first
	var total int64
	for _, c := range list(dir) {
		if c.Fav {
			continue
		}
		all = append(all, c)
		total += c.Bytes
	}
	gone := map[string]bool{}
	drop := func(c Clip) {
		removeClipFiles(dir, c.ID)
		gone[c.ID] = true
		total -= c.Bytes
		applog.Printf("clips: removed old clip %s", c.ID)
	}
	left := len(all)
	// Single kills make room first, then what was never posted, then the rest.
	rank := func(c Clip) int {
		switch {
		case c.Posted != nil:
			return 2
		case c.Kill:
			return 0
		}
		return 1
	}
	for turn := 0; turn <= 2; turn++ {
		for i := len(all) - 1; i > 0 && (total > maxBytes || left > keepClips); i-- { // the newest always stays
			c := all[i]
			if gone[c.ID] || rank(c) != turn {
				continue
			}
			drop(c)
			left--
		}
	}
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

func run(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	hideWindow(cmd)
	return cmd.CombinedOutput()
}

func lastLine(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

type costSample struct {
	at  time.Time
	cpu uint64 // 100 ns units, ffmpeg + this app
	pct float64
	mem int
}

// costLocked is what ffmpeg (pid) and this app use: CPU as a share of the
// whole PC since the last reading (two seconds apart at least), memory now.
func (m *Manager) costLocked(pid int) (float64, int) {
	now := time.Now()
	if !m.cost.at.IsZero() && now.Sub(m.cost.at) < 2*time.Second {
		return m.cost.pct, m.cost.mem
	}
	var cpu, mem uint64
	for _, p := range []int{pid, selfPID()} {
		if p <= 0 {
			continue
		}
		if c, b, ok := procCost(p); ok {
			cpu += c
			mem += b
		}
	}
	pct := 0.0
	if !m.cost.at.IsZero() && cpu >= m.cost.cpu {
		wall := now.Sub(m.cost.at).Seconds() * 1e7 // in 100 ns units
		pct = float64(cpu-m.cost.cpu) / wall / float64(runtime.NumCPU()) * 100
	}
	m.cost = costSample{at: now, cpu: cpu, pct: pct, mem: int(mem >> 20)}
	return pct, m.cost.mem
}
