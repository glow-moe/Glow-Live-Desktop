// Package update checks whether a newer desktop release is out, by asking
// GitHub's releases API from the user's own machine (their IP, their 60/hr
// budget - glow is never involved). Best-effort: any failure just means "no
// update to show".
package update

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// releasesAPI is GitHub's newest release (a var so tests can stand in for it).
var releasesAPI = "https://api.github.com/repos/glow-moe/Glow-Live-Desktop/releases/latest"

const (
	// ReleasesPage is where the "download" button sends the user.
	// ReleasesPage is where the "download" button sends people: glow.moe's L!VE
	// page, whose buttons go wherever releases live.
	ReleasesPage = "https://glow.moe/dashboard/live"
)

// Check reports the latest published release, when it was published, and
// whether `current` is behind it. A local build (anything not starting with
// "v") returns available=false and never nags the person running it.
//
// A test build ("v27.1.DEV1", handed to a few testers) also follows glow.moe's
// test channel: it takes a newer test build from there, and the real release
// once that's out (v27.1 sorts above every v27.1.DEVn). Release builds never
// look at the test channel, so a test build reaches nobody else.
func Check(current string) (latest string, published time.Time, available bool) {
	if !IsRelease(current) {
		return "", time.Time{}, false
	}
	var pick *hostedRelease
	// glow.moe first: a release it hosts is the one to take.
	if _, r, ok := releaseInfo(); ok && r != nil {
		pick, latest, published = r, r.Tag, r.PublishedAt
	} else {
		latest, published = githubLatest()
	}
	if IsTest(current) {
		hostedMu.Lock()
		d := hostedDev
		hostedMu.Unlock()
		if d != nil && (latest == "" || cmpVer(d.Tag, latest) > 0) {
			pick, latest, published = d, d.Tag, d.PublishedAt
		}
	}
	hostedMu.Lock()
	hosted = pick
	hostedMu.Unlock()
	if latest == "" {
		return "", time.Time{}, false
	}
	return latest, published, cmpVer(current, latest) < 0
}

// githubLatest is the newest release on GitHub ("" when it can't be reached).
func githubLatest() (string, time.Time) {
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Get(releasesAPI)
	if err != nil {
		return "", time.Time{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}
	}
	var body struct {
		TagName     string    `json:"tag_name"`
		PublishedAt time.Time `json:"published_at"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body.TagName == "" {
		return "", time.Time{}
	}
	return body.TagName, body.PublishedAt
}

// notesURL is one release on GitHub, for its notes.
var notesURL = "https://api.github.com/repos/glow-moe/Glow-Live-Desktop/releases/tags/"

// Notes returns release `tag`'s notes as lines of plain text (the bullets of
// the release body, markdown stripped). Nil when GitHub can't be reached.
func Notes(tag string) []string {
	// Right after an update nothing has asked glow.moe yet in this run.
	hostedMu.Lock()
	known := hosted != nil
	hostedMu.Unlock()
	if !known {
		if _, r, ok := releaseInfo(); ok && r != nil {
			hostedMu.Lock()
			hosted = r
			hostedMu.Unlock()
		}
	}
	hostedMu.Lock()
	if hosted != nil && hosted.Tag == tag && len(hosted.Notes) > 0 {
		n := append([]string(nil), hosted.Notes...)
		hostedMu.Unlock()
		return n
	}
	hostedMu.Unlock()
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Get(notesURL + tag)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var body struct {
		Body string `json:"body"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(body.Body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "* ") {
			continue
		}
		line = strings.NewReplacer("**", "", "`", "").Replace(strings.TrimSpace(line[2:]))
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// Held reports whether glow.moe put release `tag` on hold. A failed check
// isn't a hold: the day's wait after a release already guards most of it.
func Held(tag string) bool {
	hold, _, ok := releaseInfo()
	if !ok {
		return false
	}
	for _, h := range hold {
		if strings.TrimSpace(h) == tag {
			return true
		}
	}
	return false
}

// IsRelease reports whether a build label is a numbered release ("v26.9"),
// as opposed to a dev or test build, which never updates itself.
func IsRelease(version string) bool { return strings.HasPrefix(version, "v") }

// IsTest reports whether a build label is a test build ("v27.1.DEV1").
func IsTest(version string) bool {
	return IsRelease(version) && strings.Contains(strings.ToUpper(version), ".DEV")
}

// Compare orders two release labels ("v26.9.1" < "v26.10"): -1, 0 or 1.
func Compare(a, b string) int { return cmpVer(strings.TrimSpace(a), strings.TrimSpace(b)) }

// cmpVer compares dotted versions ("v1.2" vs "v1.3"), ignoring a leading "v".
// A test build ("v26.12.DEV6") sorts below its release ("v26.12") and by its
// number among the others, so a PC running one takes the real release.
func cmpVer(a, b string) int {
	pa, pb := parts(a), parts(b)
	for i := range pa {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// parts reads up to three numbers, then the test build's number (a release
// has none and gets the highest).
func parts(v string) [4]int {
	out := [4]int{0, 0, 0, math.MaxInt}
	for i, s := range strings.SplitN(strings.TrimPrefix(v, "v"), ".", 4) {
		if n, err := strconv.Atoi(s); err == nil && i < 3 {
			out[i] = n
			continue
		}
		// "DEV6": the digits at its end.
		j := len(s)
		for j > 0 && s[j-1] >= '0' && s[j-1] <= '9' {
			j--
		}
		out[3], _ = strconv.Atoi(s[j:])
		break
	}
	return out
}
