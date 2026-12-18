package orchestrator

import (
	"testing"
	"time"
)

func TestFullscreenName(t *testing.T) {
	for exe, want := range map[string]string{
		"EldenRing.exe":                "EldenRing",
		"Palworld-Win64-Shipping.exe":  "Palworld",
		"Hogwarts-WinGDK-Shipping.exe": "Hogwarts",
		"chrome.exe":                   "",
		"VLC.EXE":                      "",
		"POWERPNT.EXE":                 "",
		"explorer.exe":                 "",
		"Discord.exe":                  "",
		"SnippingTool.exe":             "",
		"yuzu.exe":                     "yuzu",
	} {
		if got := fullscreenName(exe); got != want {
			t.Errorf("fullscreenName(%q) = %q, want %q", exe, got, want)
		}
	}
}

// A snip covers the screen for a moment: only an app that stays counts.
func TestFullscreenMustStay(t *testing.T) {
	o := &Orchestrator{}
	t0 := time.Now()
	for _, c := range []struct {
		pid  uint32
		sec  int
		want bool
	}{{7, 0, false}, {7, 8, false}, {0, 9, false}, {7, 10, false}, {7, 18, false}, {7, 20, true}, {8, 22, false}} {
		if got := o.fullscreenSteady(c.pid, t0.Add(time.Duration(c.sec)*time.Second)); got != c.want {
			t.Errorf("pid %d at %ds = %v, want %v", c.pid, c.sec, got, c.want)
		}
	}
}
