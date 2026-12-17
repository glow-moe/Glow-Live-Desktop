package orchestrator

import "testing"

func TestMinecraftWindow(t *testing.T) {
	for title, want := range map[string]bool{
		"Minecraft 1.21.4": true,
		"Minecraft* 1.21.4 - Multiplayer (3rd-party Server)": true,
		"Lunar Client 1.21.4 (v2.18.3-2451)":                 true,
		"Badlion Minecraft Client v4.5.2":                    true,
		"Feather Client 1.21.4":                              true,
		"Minecraft Launcher":                                 false,
		"IntelliJ IDEA":                                      false,
		"":                                                   false,
	} {
		if got := minecraftWindow(title); got != want {
			t.Errorf("minecraftWindow(%q) = %v, want %v", title, got, want)
		}
	}
}
