package clips

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Matches: the clips of one match together, like a folder (Sam 12-28), with
// the champion, score and result where the game tells them. A clip isn't
// marked with its match: which one it's from is read off when it happened, so
// clips from before this work too. What's known of each match is kept in one
// small file in the hidden folder:
//   - every game the app watched (FollowMatch), from start to end;
//   - League's from the client's own match history (AddHistory), which has the
//     final score and knows matches from before the app kept any.
//
// Clips no known match covers are put together by the time between them.

// Match is one match (or one sitting in a game without matches).
type Match struct {
	ID    string `json:"id"`
	Game  string `json:"game"`  // as its clips have it
	Start int64  `json:"start"` // unix ms
	End   int64  `json:"end"`   // 0 while it runs
	// History: from League's match history (its end leaves out the loading
	// screen, see historyGrace).
	History bool   `json:"history,omitempty"`
	Champ   string `json:"champ,omitempty"`
	Score   string `json:"score,omitempty"`  // "12/5/4"
	Result  string `json:"result,omitempty"` // "win", "loss", "" unknown
	Kills   *int   `json:"kills,omitempty"`  // Fortnite's eliminations, nil when it can't be counted
	Place   int    `json:"place,omitempty"`  // Fortnite solo, 0 unknown
	Mode    string `json:"mode,omitempty"`
	Seconds int    `json:"seconds,omitempty"`
	// Only for the window: its clips, oldest first, and the one it's shown by.
	Clips []string `json:"clips,omitempty"`
	Cover string   `json:"cover,omitempty"`
}

// MatchInfo is what the orchestrator knows of the match on now, or (Over) of
// the one that just ended.
type MatchInfo struct {
	Key    string // names the match, "" when the game has no such thing
	Start  time.Time
	Over   bool
	Champ  string
	Score  string
	Result string
	Kills  *int
	Place  int
	Mode   string
}

const (
	matchesMax    = 1000
	historyGrace  = 6 * time.Minute // the loading screen, and the clip of the win
	sessionGrace  = 3 * time.Minute // plays the game tells about late (VALORANT's rounds)
	longestMatch  = 12 * time.Hour  // a match whose end was never seen (the PC went off)
	matchGap      = 10 * time.Minute
	sittingGap    = 30 * time.Minute
	sameStart     = 90 * time.Second // two readings of one match's start
	matchesFile   = "matches"        // no .json: that's how a clip's sidecar is told
	leagueHistory = "lol-"
)

func matchesPath(dir string) string { return filepath.Join(dir, sideDir, matchesFile) }

func readMatches(dir string) []Match {
	b, err := os.ReadFile(matchesPath(dir))
	if err != nil {
		return nil
	}
	var out []Match
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// putMatches adds matches to the file, or replaces the ones it has.
func putMatches(dir string, add ...Match) {
	if len(add) == 0 {
		return
	}
	metaMu.Lock()
	defer metaMu.Unlock()
	all := readMatches(dir)
	at := map[string]int{}
	for i, x := range all {
		at[x.ID] = i
	}
	for _, x := range add {
		x.Clips, x.Cover = nil, ""
		if i, ok := at[x.ID]; ok {
			all[i] = x
		} else {
			at[x.ID] = len(all)
			all = append(all, x)
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Start < all[j].Start })
	if len(all) > matchesMax {
		all = all[len(all)-matchesMax:]
	}
	b, _ := json.Marshal(all)
	if ensureSideDir(dir) != nil {
		return
	}
	tmp := matchesPath(dir) + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, matchesPath(dir))
	}
}

// curMatch is the match on now.
type curMatch struct {
	key string
	m   Match
}

// FollowMatch notes the match on now, after Follow with the same status: a new
// one when a game starts or its key changes, its end when it's over.
func (m *Manager) FollowMatch(info MatchInfo) {
	now := time.Now()
	m.mu.Lock()
	dir, game := m.libraryDirLocked(), m.clipNameLocked()
	live := m.live && m.set.On && m.openLocked()
	var save []Match
	end := func() {
		m.cur.m.End = now.UnixMilli()
		save = append(save, m.cur.m)
		m.cur = nil
	}
	if m.cur != nil && (!live || m.cur.m.Game != game || (info.Key != "" && !info.Over && info.Key != m.cur.key)) {
		// Its last word, when it's about this one.
		if info.Over && info.Key != "" && info.Key == m.cur.key {
			m.cur.m.take(info)
		}
		end()
	}
	if live && !info.Over {
		if m.cur == nil {
			start := info.Start
			if start.IsZero() || start.After(now) {
				start = now
			}
			m.cur = &curMatch{key: info.Key, m: Match{ID: fmt.Sprintf("%s-%d", game, start.UnixMilli()), Game: game, Start: start.UnixMilli()}}
			// The same one again: the game didn't answer for a moment, or the
			// app was restarted.
			if again := resumed(readMatches(dir), game, info.Start, now); again != nil {
				again.End = 0
				m.cur.m = *again
			}
			m.cur.m.take(info)
			save = append(save, m.cur.m)
		} else if m.cur.m.take(info) {
			save = append(save, m.cur.m)
		}
	}
	m.mu.Unlock()
	putMatches(dir, save...)
}

// resumed is the match in all that a game starting now goes on with: by its
// start where the game tells it, by a short break where it doesn't.
func resumed(all []Match, game string, start, now time.Time) *Match {
	for i := len(all) - 1; i >= 0; i-- {
		x := all[i]
		if x.History || !strings.EqualFold(x.Game, game) {
			continue
		}
		if !start.IsZero() {
			if d := time.Duration(x.Start-start.UnixMilli()) * time.Millisecond; d.Abs() <= sameStart {
				return &x
			}
			continue
		}
		gap := matchGap
		if autoGames[game] {
			gap = time.Minute
		}
		if x.End > 0 && now.UnixMilli()-x.End <= gap.Milliseconds() {
			return &x
		}
		return nil
	}
	return nil
}

// take keeps what info knows; true when something changed.
func (x *Match) take(i MatchInfo) bool {
	was, _ := json.Marshal(x)
	set := func(to *string, v string) {
		if v != "" {
			*to = v
		}
	}
	set(&x.Champ, i.Champ)
	set(&x.Score, i.Score)
	set(&x.Result, i.Result)
	set(&x.Mode, i.Mode)
	if i.Kills != nil {
		n := *i.Kills
		x.Kills = &n
	}
	if i.Place > 0 {
		x.Place = i.Place
	}
	now, _ := json.Marshal(x)
	return string(was) != string(now)
}

// AddHistory keeps League matches from the client's history.
func (m *Manager) AddHistory(list []Match) {
	for i := range list {
		list[i].History = true
	}
	putMatches(m.LibraryDir(), list...)
}

// HistoryID is a League match's id here.
func HistoryID(gameID int64) string { return fmt.Sprintf("%s%d", leagueHistory, gameID) }

// Matches is clips put together by match, the latest first.
func (m *Manager) Matches(clips []Clip) []Match {
	return groupMatches(clips, readMatches(m.LibraryDir()), time.Now())
}

func groupMatches(clips []Clip, known []Match, now time.Time) []Match {
	ms := func(d time.Duration) int64 { return d.Milliseconds() }
	type span struct {
		m               Match
		from, to, grace int64 // grace: clips that came a little after its end
	}
	var spans []span
	for _, k := range known {
		if k.History {
			spans = append(spans, span{k, k.Start, k.End, k.End + ms(historyGrace)})
		}
	}
	history := len(spans)
	for _, k := range known {
		if k.History {
			continue
		}
		end := k.End
		if end == 0 {
			end = min(now.UnixMilli(), k.Start+ms(longestMatch))
		}
		// One the history has too is the history's, up to the end the app saw.
		twice := false
		for i := range spans[:history] {
			h := &spans[i]
			if mid := (k.Start + end) / 2; strings.EqualFold(h.m.Game, k.Game) && mid >= h.from && mid <= h.grace {
				h.to, h.grace, twice = max(h.to, end), max(h.grace, end+ms(sessionGrace)), true
				break
			}
		}
		if !twice {
			spans = append(spans, span{k, k.Start, end, end + ms(sessionGrace)})
		}
	}
	// Newest first, so a match whose end was never seen gives way to the next.
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].m.Start > spans[j].m.Start })
	// The match a clip is in; else the one that had just ended.
	matchOf := func(c Clip) *Match {
		for _, late := range []bool{false, true} {
			for i := range spans {
				s := &spans[i]
				to := s.to
				if late {
					to = s.grace
				}
				if strings.EqualFold(s.m.Game, c.Game) && c.At >= s.from && c.At <= to {
					return &s.m
				}
			}
		}
		return nil
	}
	got := map[string]*Match{}
	best := map[string]int{}
	var order []string
	put := func(k Match, c Clip) {
		g := got[k.ID]
		if g == nil {
			k.Clips = nil
			g = &k
			got[k.ID] = g
			best[k.ID] = -1
			order = append(order, k.ID)
		}
		g.Clips = append(g.Clips, c.ID)
		if s := momentScore(c.Title); s > best[k.ID] {
			best[k.ID], g.Cover = s, c.ID
		}
	}
	byTime := append([]Clip{}, clips...)
	sort.SliceStable(byTime, func(i, j int) bool { return byTime[i].At < byTime[j].At })
	last := map[string]Match{} // the group by time each game is in
	for _, c := range byTime {
		if k := matchOf(c); k != nil {
			put(*k, c)
			delete(last, c.Game)
			continue
		}
		gap := sittingGap
		if autoGames[c.Game] {
			gap = matchGap
		}
		g, ok := last[c.Game]
		if !ok || c.At-g.End > ms(gap) {
			g = Match{ID: fmt.Sprintf("t-%s-%d", c.Game, c.At), Game: c.Game, Start: c.At}
		}
		g.End = c.At
		last[c.Game] = g
		put(g, c)
		got[g.ID].End = c.At
		if t := strings.ToUpper(c.Title); strings.HasPrefix(t, "VICTORY") {
			got[g.ID].Result = "win"
			delete(last, c.Game) // won: the next clip is another match's
		}
		if _, champ, ok := strings.Cut(c.Title, " as "); ok && c.Auto && got[g.ID].Champ == "" {
			got[g.ID].Champ = champ
		}
	}
	out := make([]Match, 0, len(order))
	for _, id := range order {
		out = append(out, *got[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start > out[j].Start })
	return out
}
