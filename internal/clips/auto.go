package clips

// Auto-post: the app picks the best of the big plays it clipped and sends
// them to glow.moe on its own, after the match, where only the member sees
// them until they press Publish (24 hours, then glow.moe drops them). With
// AutoPublish (on by default) they go up like the member's own Post instead:
// glow.moe's checks and a new account's review apply the same.
//
// What goes:
//  1. Only clips the app caught (a penta, an ace, a Victory Royale), never
//     the clip key's.
//  2. Only clean ones: the game was in front, filling the screen, for the
//     whole clip (sampled every second while recording). An alt-tab, a
//     browser or Discord in front keeps it on this PC.
//  3. One of each kind a day (Sam 12-15: someone with 3 or 4 League aces a
//     day posts one): the same kind of play within 24 hours of one that went,
//     or of a better one waiting, stays on this PC. The best of a run goes
//     (a tie goes to the first).
//  4. Not too many: AutoPerDay a day (3 unless set), and never the month's
//     last few posts (autoSpare stay for the member's own Post).
//  5. After the match: nothing is sent while a game is live, so the upload
//     never costs ping.

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
)

const (
	autoFold     = 24 * time.Hour
	autoSpare    = 5           // the month's posts auto-post leaves for the member
	autoAfter    = time.Minute // wait this long after a game ends
	focusEvery   = time.Second // how often the front window is sampled
	focusKeep    = 150         // samples kept (2.5 minutes)
	defaultDaily = 3
)

type focusSample struct {
	at   time.Time
	pid  uint32
	full bool
}

// cleanSpan: the same window was in front and filled the screen for the whole
// of from..to, judged by the one in front at the moment itself. Gaps in the
// samples (the sampler stalled) make it not clean.
func cleanSpan(samples []focusSample, from, to, at time.Time) bool {
	var in []focusSample
	for _, s := range samples {
		if !s.at.Before(from.Add(-focusEvery)) && !s.at.After(to.Add(focusEvery)) {
			in = append(in, s)
		}
	}
	need := int(to.Sub(from)/focusEvery) - 2
	if need < 3 {
		need = 3
	}
	if len(in) < need {
		return false
	}
	ref := in[0]
	for _, s := range in {
		if absDur(s.at.Sub(at)) < absDur(ref.at.Sub(at)) {
			ref = s
		}
	}
	if ref.pid == 0 {
		return false
	}
	for _, s := range in {
		if s.pid != ref.pid || !s.full {
			return false
		}
	}
	return true
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// momentScore ranks a big play by its title (the orchestrator's words).
func momentScore(title string) int {
	t := strings.ToUpper(strings.TrimSpace(title))
	switch {
	case strings.HasPrefix(t, "PENTA"), strings.HasPrefix(t, "VICTORY ROYALE"), strings.HasPrefix(t, "RAMPAGE"):
		return 100
	case strings.HasPrefix(t, "VICTORY"), strings.HasPrefix(t, "ACHIEVEMENT"), strings.HasPrefix(t, "BADGE: "):
		// A win, an achievement or a Roblox badge (before the rest: an achievement's own name
		// can say "steal" or "ace"): kept on the PC, never auto-posted.
		return 40
	case strings.HasPrefix(t, "BEYOND GODLIKE"): // Dota: ten kills without dying
		return 90
	case strings.HasPrefix(t, "ACE ON"): // CS2, VALORANT: the whole enemy team alone
		return 90
	case strings.HasPrefix(t, "QUADRA"), strings.HasPrefix(t, "ULTRA KILL"), strings.HasPrefix(t, "4K"):
		return 75
	case strings.Contains(t, "STEAL"), strings.HasPrefix(t, "CLUTCH"):
		return 70
	case strings.HasPrefix(t, "ACE"):
		return 60
	case strings.HasPrefix(t, "TRIPLE"), strings.HasPrefix(t, "3K"):
		return 30
	case strings.HasPrefix(t, "DOUBLE"):
		return 15
	case strings.HasPrefix(t, "2K"):
		return 10
	case strings.HasPrefix(t, "KILL"):
		return 5
	}
	return 50
}

// smallKill: a kill that isn't a big play ("KILL as Ahri", "2K on Mirage").
// Saved like the rest (Settings.Kills), without a sound or a note, never
// auto-posted, and the first to go when the folder is full.
func smallKill(title string) bool {
	t := strings.ToUpper(strings.TrimSpace(title))
	return strings.HasPrefix(t, "KILL ") || t == "KILL" || strings.HasPrefix(t, "2K")
}

// autoMin: plays below this are saved on the PC but never auto-posted (a
// double or a triple, many a match; a win, an achievement: Sam 12-15).
const autoMin = 50

// momentKind groups plays that are "the same again".
func momentKind(title string) string {
	t := strings.ToUpper(strings.TrimSpace(title))
	switch {
	case strings.HasPrefix(t, "PENTA"):
		return "penta"
	case strings.HasPrefix(t, "VICTORY ROYALE"):
		return "victory"
	case strings.HasPrefix(t, "VICTORY"):
		return "win"
	case strings.HasPrefix(t, "ACHIEVEMENT"):
		return "achievement"
	case strings.HasPrefix(t, "BADGE: "):
		return "badge"
	case strings.HasPrefix(t, "BEYOND GODLIKE"):
		return "godlike"
	case strings.HasPrefix(t, "ACE ON"):
		return "cs2-ace"
	case strings.HasPrefix(t, "RAMPAGE"):
		return "rampage"
	case strings.HasPrefix(t, "QUADRA"), strings.HasPrefix(t, "ULTRA KILL"), strings.HasPrefix(t, "4K"):
		return "quadra"
	case strings.HasPrefix(t, "CLUTCH"):
		return "clutch"
	case strings.Contains(t, "STEAL"):
		return "steal"
	case strings.HasPrefix(t, "ACE"):
		return "ace"
	}
	return "other:" + t
}

type autoCand struct {
	ID    string
	Title string
	At    time.Time
	Clean bool
}

// pickAuto is which candidates go now, oldest first. sent: what auto-post
// already sent in the last day.
func pickAuto(cands, sent []autoCand, perDay int, now time.Time) []string {
	room := perDay
	for _, s := range sent {
		if now.Sub(s.At) < 24*time.Hour {
			room--
		}
	}
	if room <= 0 {
		return nil
	}
	var pool []autoCand
	for _, c := range cands {
		if !c.Clean || !c.At.After(now.Add(-24*time.Hour)) {
			continue
		}
		dup := false
		for _, s := range sent {
			if momentKind(s.Title) == momentKind(c.Title) && absDur(s.At.Sub(c.At)) < autoFold {
				dup = true // one of these went already
				break
			}
		}
		if !dup {
			pool = append(pool, c)
		}
	}
	// The best of each run of the same kind.
	sort.SliceStable(pool, func(i, j int) bool { return pool[i].At.Before(pool[j].At) })
	var best []autoCand
	for _, c := range pool {
		replaced := false
		for i, b := range best {
			if momentKind(b.Title) == momentKind(c.Title) && absDur(b.At.Sub(c.At)) < autoFold {
				if momentScore(c.Title) > momentScore(b.Title) {
					best[i] = c
				}
				replaced = true
				break
			}
		}
		if !replaced {
			best = append(best, c)
		}
	}
	sort.SliceStable(best, func(i, j int) bool { return momentScore(best[i].Title) > momentScore(best[j].Title) })
	if len(best) == 0 {
		return nil
	}
	if len(best) > room {
		best = best[:room]
	}
	sort.SliceStable(best, func(i, j int) bool { return best[i].At.Before(best[j].At) })
	ids := make([]string, len(best))
	for i, b := range best {
		ids[i] = b.ID
	}
	return ids
}

// SetSite gives auto-post its line to glow.moe (asked fresh each time: the
// account can change) and what to do when a clip went up.
func (m *Manager) SetSite(site func() SiteCall, onAuto func(Clip)) {
	m.mu.Lock()
	m.site, m.onAuto = site, onAuto
	m.mu.Unlock()
}

// watchFocus samples the front window while this buffer records.
func (m *Manager) watchFocus(rec recorder) {
	t := time.NewTicker(focusEvery)
	defer t.Stop()
	m.mu.Lock()
	w := &windowWatch{win: m.win, target: m.target, began: time.Now()}
	m.mu.Unlock()
	for range t.C {
		m.mu.Lock()
		if m.rec != rec {
			m.mu.Unlock()
			return
		}
		m.mu.Unlock()
		m.watchWindow(rec, w)
		pid, full := sampleFocus()
		m.mu.Lock()
		m.focus = append(m.focus, focusSample{at: time.Now(), pid: pid, full: full})
		if len(m.focus) > focusKeep {
			m.focus = m.focus[len(m.focus)-focusKeep:]
		}
		m.mu.Unlock()
	}
}

// autoSoon looks at the queue once the game has been over a minute.
func (m *Manager) autoSoonLocked() {
	if len(m.autoQueue) == 0 || m.autoTimer {
		return
	}
	m.autoTimer = true
	time.AfterFunc(autoAfter, func() {
		m.mu.Lock()
		m.autoTimer = false
		m.mu.Unlock()
		m.runAuto()
	})
}

// runAuto sends what pickAuto picks from the queue, one at a time.
func (m *Manager) runAuto() {
	m.mu.Lock()
	if m.live || m.autoBusy || len(m.autoQueue) == 0 || m.site == nil || !m.set.AutoPost {
		if m.live || !m.set.AutoPost {
			// Over when the game is: Follow calls back in. Off: drop the queue.
			if !m.set.AutoPost {
				m.autoQueue = nil
			}
		}
		m.mu.Unlock()
		return
	}
	m.autoBusy = true
	queue := m.autoQueue
	m.autoQueue = nil
	perDay := m.set.AutoPerDay
	if perDay <= 0 {
		perDay = defaultDaily
	}
	publish := m.set.AutoPublish
	site, onAuto, dir := m.site, m.onAuto, m.libraryDirLocked()
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.autoBusy = false
		m.mu.Unlock()
	}()

	var cands, sent []autoCand
	inQueue := map[string]bool{}
	for _, id := range queue {
		inQueue[id] = true
	}
	for _, c := range list(dir) {
		meta, ok := readMeta(dir, c.ID)
		if !ok {
			continue
		}
		if meta.Posted != nil && meta.Posted.Auto {
			sent = append(sent, autoCand{ID: c.ID, Title: meta.Title, At: time.UnixMilli(meta.Posted.At)})
		}
		if inQueue[c.ID] && meta.Posted == nil {
			cands = append(cands, autoCand{ID: c.ID, Title: meta.Title, At: time.UnixMilli(meta.At), Clean: meta.Clean})
		}
	}
	pick := pickAuto(cands, sent, perDay, time.Now())
	if len(pick) == 0 {
		return
	}
	call := site()
	for _, id := range pick {
		var q struct {
			Quota *Quota `json:"quota"`
		}
		if status, err := call(http.MethodGet, nil, &q); err != nil || status != http.StatusOK || q.Quota == nil {
			return
		}
		if q.Quota.Paused || q.Quota.Limit-q.Quota.Used <= autoSpare || q.Quota.AutoToday >= q.Quota.AutoLimit {
			applog.Printf("clips: auto-post holds (%d of %d used, paused %v)", q.Quota.Used, q.Quota.Limit, q.Quota.Paused)
			return
		}
		meta, ok := readMeta(dir, id)
		if !ok || meta.Posted != nil {
			continue
		}
		if !m.beginPost(id) {
			continue
		}
		posted, err := postClip(dir, id, meta, call, !publish, Cut{}, m.nameNow(), func(stage string, pct int) { m.setPost(id, stage, pct) })
		posted.Auto = true // counts toward the day either way
		if !m.endPost(dir, id, meta, posted, err, nil, call) {
			continue
		}
		how := "published"
		if posted.Private {
			how = "waits for Publish"
		} else if posted.Review {
			how = "in review"
		}
		applog.Printf("clips: auto-posted %s (%s)", id, how)
		if onAuto != nil {
			onAuto(Clip{ID: id, Title: meta.Title, Game: meta.Game, At: meta.At, Seconds: meta.Seconds, Posted: &posted})
		}
	}
}
