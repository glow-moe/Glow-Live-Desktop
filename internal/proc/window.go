package proc

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Target says which game's window clips record: the app's key for the game
// ("league"), and what the reader that found it knows besides.
type Target struct {
	Key   string // Status.Game
	Exe   string // the exe the site's list named ("pc")
	AppID int    // the Steam game
	PID   uint32 // the full-screen fallback's process
}

// Window is a game's window: its size inside, and whether it's minimized.
type Window struct {
	HWND uintptr
	PID  uint32
	W, H int
	Min  bool
}

// gameExes are the games the app reads itself, by their own exe.
var gameExes = map[string][]string{
	"league":   {"League of Legends.exe"},
	"tft":      {"TFTClient-Win64-Shipping.exe", "League of Legends.exe"},
	"valorant": {"VALORANT-Win64-Shipping.exe"},
	"cs2":      {"cs2.exe"},
	"dota2":    {"dota2.exe"},
	"fortnite": {"FortniteClient-Win64-Shipping.exe", "FortniteClient-Win64-Shipping_EAC_EOS.exe"},
	"roblox":   {"RobloxPlayerBeta.exe", "Windows10Universal.exe"},
}

const bedrockExe = "Minecraft.Windows.exe"

// exeFits: a process with this exe can be the game (Java Minecraft also needs
// its title, a Steam game its folder: titleNeeded, AppID).
func (t Target) exeFits(exe string) bool {
	switch {
	case t.PID != 0:
		return true // told by process, not by name
	case t.Key == "splitcraft":
		return isJava(exe) || strings.EqualFold(exe, bedrockExe)
	case t.Key == "pc":
		return strings.EqualFold(exe, t.Exe) || (t.Exe == "" && isJava(exe))
	case t.Key == "forza":
		return strings.HasPrefix(strings.ToLower(exe), "forza")
	}
	for _, x := range gameExes[t.Key] {
		if strings.EqualFold(exe, x) {
			return true
		}
	}
	return false
}

func isJava(exe string) bool {
	return strings.EqualFold(exe, "javaw.exe") || strings.EqualFold(exe, "java.exe")
}

// MinecraftTitle: the game's own window ("Minecraft 1.21.4", "Minecraft*
// 1.21.4 - Multiplayer") or one of the clients people play it in. The
// launcher ("Minecraft Launcher") is not the game.
func MinecraftTitle(title string) bool {
	t := strings.ToLower(strings.TrimSpace(title))
	if strings.HasPrefix(t, "minecraft launcher") {
		return false
	}
	if strings.HasPrefix(t, "minecraft") {
		return true
	}
	for _, c := range []string{"lunar client", "badlion minecraft client", "feather client", "labymod"} {
		if strings.HasPrefix(t, c) {
			return true
		}
	}
	return false
}

var installDir = regexp.MustCompile(`(?i)"installdir"\s+"([^"]+)"`)

// steamFolder splits a program's path into its Steam library ("...\steamapps")
// and the game's folder under common ("Contagion"). Not ok outside Steam.
func steamFolder(path string) (lib, dir string, ok bool) {
	p := strings.ReplaceAll(path, "/", `\`)
	i := strings.LastIndex(strings.ToLower(p), `\steamapps\common\`)
	if i < 0 {
		return "", "", false
	}
	rest := p[i+len(`\steamapps\common\`):]
	j := strings.IndexByte(rest, '\\')
	if j <= 0 {
		return "", "", false
	}
	return p[:i+len(`\steamapps`)], rest[:j], true
}

// steamPathIs: the program at path belongs to this Steam game, by the note
// Steam keeps of the folder it's installed in (appmanifest_<id>.acf).
func steamPathIs(path string, manifest func(lib string) ([]byte, error)) bool {
	lib, dir, ok := steamFolder(path)
	if !ok {
		return false
	}
	b, err := manifest(lib)
	if err != nil {
		return false
	}
	m := installDir.FindSubmatch(b)
	return m != nil && strings.EqualFold(filepath.Clean(string(m[1])), filepath.Clean(dir))
}
