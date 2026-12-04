package tft

import (
	"encoding/json"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

// Set 19's client no longer writes the Little Legend's art name to TFT.log in
// the menus; it writes the content id it equipped instead ("Successfully
// equipped [138b870c-...] in [COMPANION_SLOT] slot"). Community Dragon's
// companion list turns that id into the art name the rest of the app (and the
// site) already uses: "Tooltip_ChibiAhri_Base_Classic_Tier1.png" ->
// "ChibiAhri_Base_Classic_Tier1".

var companionsURL = "https://raw.communitydragon.org/latest/plugins/rcp-be-lol-game-data/global/default/v1/companions.json"

var companionsClient = &http.Client{Timeout: 15 * time.Second}

var (
	cmu      sync.Mutex
	cByID    map[string]string
	cLoading bool
	cTried   time.Time
)

// retryAfter is how long a failed (or not yet listed) lookup waits before the
// list is fetched again.
const retryAfter = 10 * time.Minute

// companionArt is the art name for an equipped content id, or "" while the
// list loads (in the background) or when the id isn't in it.
func companionArt(id string) string {
	cmu.Lock()
	defer cmu.Unlock()
	if a, ok := cByID[id]; ok {
		return a
	}
	if !cLoading && (cTried.IsZero() || time.Since(cTried) > retryAfter) {
		cLoading, cTried = true, time.Now()
		go loadCompanions()
	}
	return ""
}

func loadCompanions() {
	m := fetchCompanions()
	cmu.Lock()
	defer cmu.Unlock()
	cLoading = false
	if len(m) > 0 {
		cByID = m
	}
}

func fetchCompanions() map[string]string {
	resp, err := companionsClient.Get(companionsURL)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var list []struct {
		ContentID    string `json:"contentId"`
		LoadoutsIcon string `json:"loadoutsIcon"`
	}
	if json.NewDecoder(resp.Body).Decode(&list) != nil {
		return nil
	}
	out := make(map[string]string, len(list))
	for _, c := range list {
		if a := artName(c.LoadoutsIcon); a != "" && c.ContentID != "" {
			out[strings.ToLower(c.ContentID)] = a
		}
	}
	return out
}

// artName is the art name in a loadouts icon path, or "" when it isn't one.
func artName(icon string) string {
	b := strings.TrimSuffix(path.Base(icon), ".png")
	if len(b) > len("Tooltip_") && strings.EqualFold(b[:len("Tooltip_")], "Tooltip_") {
		b = b[len("Tooltip_"):]
	}
	if !petName.MatchString(b) {
		return ""
	}
	return b
}

// setCompanionsForTest fills the list without the network.
func setCompanionsForTest(m map[string]string) {
	cmu.Lock()
	defer cmu.Unlock()
	cByID, cLoading, cTried = m, false, time.Now()
}
