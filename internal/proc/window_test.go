package proc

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
		if got := MinecraftTitle(title); got != want {
			t.Errorf("MinecraftTitle(%q) = %v, want %v", title, got, want)
		}
	}
}

func TestSteamPathIs(t *testing.T) {
	asked := ""
	note := func(lib string) ([]byte, error) {
		asked = lib
		return []byte("\"AppState\"\n{\n\t\"appid\"\t\t\"238430\"\n\t\"installdir\"\t\t\"Contagion\"\n}"), nil
	}
	if !steamPathIs(`D:\SteamLibrary\steamapps\common\contagion\bin\contagion.exe`, note) || asked != `D:\SteamLibrary\steamapps` {
		t.Fatalf("the game's own exe isn't it (asked %q)", asked)
	}
	for _, p := range []string{
		`D:\SteamLibrary\steamapps\common\wallpaper_engine\wallpaper64.exe`,
		`C:\Program Files\Google\Chrome\Application\chrome.exe`, `D:\steamapps\common\x.exe`, "",
	} {
		if steamPathIs(p, note) {
			t.Errorf("%q is not Contagion", p)
		}
	}
}

func TestExeFits(t *testing.T) {
	for _, c := range []struct {
		t    Target
		exe  string
		want bool
	}{
		{Target{Key: "league"}, "league of legends.exe", true},
		{Target{Key: "league"}, "LeagueClientUx.exe", false},
		{Target{Key: "pc", Exe: "StarRail.exe"}, "starrail.exe", true},
		{Target{Key: "pc", Exe: "StarRail.exe"}, "javaw.exe", false},
		{Target{Key: "pc"}, "javaw.exe", true},
		{Target{Key: "splitcraft"}, "Minecraft.Windows.exe", true},
		{Target{Key: "splitcraft"}, "chrome.exe", false},
		{Target{Key: "forza"}, "ForzaHorizon5.exe", true},
		{Target{}, "chrome.exe", false},
	} {
		if got := c.t.exeFits(c.exe); got != c.want {
			t.Errorf("%+v with %s = %v", c.t, c.exe, got)
		}
	}
}
