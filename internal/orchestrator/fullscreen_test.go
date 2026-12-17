package orchestrator

import "testing"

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
		"yuzu.exe":                     "yuzu",
	} {
		if got := fullscreenName(exe); got != want {
			t.Errorf("fullscreenName(%q) = %q, want %q", exe, got, want)
		}
	}
}
