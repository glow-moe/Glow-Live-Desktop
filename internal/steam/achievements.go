package steam

// Achievements unlocked while a game runs, read from Steam's own cache on
// this PC (Steam\appcache\stats): UserGameStats_<account>_<appid>.bin has each
// achievement's unlock time, UserGameStatsSchema_<appid>.bin its name. Steam
// writes the first as the game stores its stats, so a new unlock shows up
// within seconds, with no key and nothing asked of glow.moe. Both files are
// Steam's binary KeyValues.

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// kv is one binary KeyValues node: a value or a subtree.
type kv struct {
	str  string
	num  int64
	kids map[string]*kv
}

func (n *kv) get(path ...string) *kv {
	for _, p := range path {
		if n == nil || n.kids == nil {
			return nil
		}
		n = n.kids[p]
	}
	return n
}

// parseKV reads binary KeyValues (type byte, key, value; 8 ends a subtree).
func parseKV(b []byte) *kv {
	root := &kv{kids: map[string]*kv{}}
	i, ok := parseKids(b, 0, root, 0)
	if !ok || i == 0 {
		return nil
	}
	return root
}

func cstr(b []byte, i int) (string, int, bool) {
	j := bytes.IndexByte(b[i:], 0)
	if j < 0 {
		return "", len(b), false
	}
	return string(b[i : i+j]), i + j + 1, true
}

func parseKids(b []byte, i int, into *kv, depth int) (int, bool) {
	if depth > 32 {
		return i, false
	}
	for i < len(b) {
		t := b[i]
		i++
		if t == 8 || t == 11 {
			return i, true
		}
		key, next, ok := cstr(b, i)
		if !ok {
			return i, false
		}
		i = next
		n := &kv{}
		switch t {
		case 0:
			n.kids = map[string]*kv{}
			if i, ok = parseKids(b, i, n, depth+1); !ok {
				return i, false
			}
		case 1:
			if n.str, i, ok = cstr(b, i); !ok {
				return i, false
			}
		case 2, 3, 4, 6:
			if i+4 > len(b) {
				return i, false
			}
			n.num = int64(int32(binary.LittleEndian.Uint32(b[i:])))
			i += 4
		case 7, 10:
			if i+8 > len(b) {
				return i, false
			}
			n.num = int64(binary.LittleEndian.Uint64(b[i:]))
			i += 8
		default:
			return i, false
		}
		into.kids[key] = n
	}
	return i, true
}

// statsDir is Steam's stats cache on this PC, "" when there is none.
func statsDir() string {
	for _, cfg := range loginUsersPaths() {
		d := filepath.Join(filepath.Dir(filepath.Dir(cfg)), "appcache", "stats") // .../Steam/config/loginusers.vdf
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return d
		}
	}
	return ""
}

// statsFile is the newest UserGameStats file for appID (the account playing
// writes it; another account on this PC has an older one).
func statsFile(dir string, appID int) (string, time.Time) {
	matches, _ := filepath.Glob(filepath.Join(dir, "UserGameStats_*_"+strconv.Itoa(appID)+".bin"))
	var best string
	var at time.Time
	for _, m := range matches {
		if st, err := os.Stat(m); err == nil && st.ModTime().After(at) {
			best, at = m, st.ModTime()
		}
	}
	return best, at
}

// unlocks is each unlocked achievement ("stat/bit") and when, from a
// UserGameStats file.
func unlocks(b []byte) map[string]int64 {
	root := parseKV(b)
	cache := root.get("cache")
	if cache == nil {
		return nil
	}
	out := map[string]int64{}
	for stat, n := range cache.kids {
		times := n.get("AchievementTimes")
		if times == nil {
			continue
		}
		for bit, t := range times.kids {
			out[stat+"/"+bit] = t.num
		}
	}
	return out
}

// achievementName is an achievement's English name from the schema ("" when
// the schema doesn't have it).
func achievementName(schema []byte, appID int, key string) string {
	stat, bit, ok := strings.Cut(key, "/")
	if !ok {
		return ""
	}
	root := parseKV(schema)
	a := root.get(strconv.Itoa(appID), "stats", stat, "bits", bit)
	if a == nil {
		return ""
	}
	name := a.get("display", "name")
	if name == nil {
		return ""
	}
	if name.kids != nil {
		if e := name.get("english"); e != nil {
			return strings.TrimSpace(e.str)
		}
		return ""
	}
	return strings.TrimSpace(name.str)
}

// RunningAppID is the Steam game running now (0: none or unknown).
func RunningAppID() int {
	id, _ := runningAppID()
	return id
}

// AchievementWatch follows one game's unlocks. Not safe for use by more than
// one goroutine.
type AchievementWatch struct {
	dir     string
	appID   int
	mod     time.Time
	seen    map[string]int64
	checked time.Time
}

// achievementFresh: an unlock this old or older when first seen is from
// before (a sync from another PC), not a clip.
const achievementFresh = 2 * time.Minute

// Check returns the names of achievements unlocked since the last Check for
// the game running now (appID 0: none). The first look at a game only learns
// what it already has. It reads the file only when Steam wrote it.
func (w *AchievementWatch) Check(appID int, now time.Time) []string {
	if appID <= 0 {
		w.appID, w.seen = 0, nil
		return nil
	}
	if now.Sub(w.checked) < 2*time.Second && w.appID == appID {
		return nil
	}
	w.checked = now
	if w.dir == "" {
		if w.dir = statsDir(); w.dir == "" {
			return nil
		}
	}
	file, mod := statsFile(w.dir, appID)
	if w.appID != appID {
		w.appID, w.mod, w.seen = appID, time.Time{}, nil
	}
	if file == "" || mod.Equal(w.mod) {
		return nil
	}
	w.mod = mod
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	got := unlocks(b)
	if got == nil {
		return nil
	}
	first := w.seen == nil
	prev := w.seen
	w.seen = got
	if first {
		return nil
	}
	var fresh []string
	for k, at := range got {
		if _, had := prev[k]; had {
			continue
		}
		if at > 0 && now.Sub(time.Unix(at, 0)) > achievementFresh {
			continue
		}
		fresh = append(fresh, k)
	}
	if len(fresh) == 0 {
		return nil
	}
	sort.Strings(fresh)
	schema, _ := os.ReadFile(filepath.Join(w.dir, "UserGameStatsSchema_"+strconv.Itoa(appID)+".bin"))
	names := make([]string, 0, len(fresh))
	for _, k := range fresh {
		n := achievementName(schema, appID, k)
		if n == "" {
			n = "Unlocked"
		}
		names = append(names, n)
	}
	return names
}
