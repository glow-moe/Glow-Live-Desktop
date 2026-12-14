package gui

import (
	"testing"

	"github.com/glow-moe/glow-collector/internal/config"
)

func TestCloudPrefs(t *testing.T) {
	c := config.Default()
	c.Token, c.ClipsDir, c.ClipsMic, c.AutoStart = "tok", `D:\Clips`, "default", true
	c.ClipsKey, c.Theme, c.ClipsKeySec, c.HiddenGames = "F5", "dark", 30, []int{570}
	p := cloudPrefs(c)
	for _, k := range []string{"token", "clipsDir", "clipsMic", "autoStart", "endpoint"} {
		if _, ok := p[k]; ok {
			t.Errorf("%s went up with the cloud copy", k)
		}
	}
	if p["clipsKey"] != "F5" || p["theme"] != "dark" {
		t.Fatalf("prefs: %v", p)
	}

	// Another PC takes them; its own folder, mic and token stay.
	other := config.Default()
	other.Token, other.ClipsDir, other.ClipsMic = "other", `E:\x`, ""
	got := withCloud(other, p)
	if got.ClipsKey != "F5" || got.Theme != "dark" || got.ClipsKeySec != 30 || len(got.HiddenGames) != 1 {
		t.Fatalf("took: key %q theme %q sec %d hidden %v", got.ClipsKey, got.Theme, got.ClipsKeySec, got.HiddenGames)
	}
	if got.Token != "other" || got.ClipsDir != `E:\x` || got.ClipsMic != "" {
		t.Fatalf("the PC's own changed: %+v", got)
	}

	// A reset (nothing in the cloud copy) puts every synced setting back.
	reset := withCloud(got, map[string]any{})
	if reset.ClipsKey != config.Default().ClipsKey || reset.Theme != "" || reset.ClipsKeySec != config.Default().ClipsKeySec || len(reset.HiddenGames) != 0 {
		t.Fatalf("reset: key %q theme %q sec %d hidden %v", reset.ClipsKey, reset.Theme, reset.ClipsKeySec, reset.HiddenGames)
	}
	if reset.Token != "other" {
		t.Fatal("reset dropped the link")
	}
}
