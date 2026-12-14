package clips

import (
	"strings"
)

// The clip key, as the member picked it: "Alt+F8", "F5", "Ctrl+Shift+K".
// Modifiers (Ctrl, Alt, Shift, Win) then one key: F1-F24, A-Z, 0-9.

const (
	modAlt      = 0x0001
	modControl  = 0x0002
	modShift    = 0x0004
	modWin      = 0x0008
	modNoRepeat = 0x4000

	// DefaultKey is the clip key until the member picks another.
	DefaultKey = "Alt+F8"
)

// ParseKey reads a key the member picked: the RegisterHotKey modifiers, the
// virtual key, and the key written the same way every time. ok is false for
// anything else (a key that isn't one of these, two keys, no key).
func ParseKey(spec string) (mods uint32, vk uint32, name string, ok bool) {
	var key string
	var parts []string
	for _, p := range strings.Split(spec, "+") {
		p = strings.TrimSpace(p)
		switch strings.ToLower(p) {
		case "ctrl", "control":
			mods |= modControl
		case "alt":
			mods |= modAlt
		case "shift":
			mods |= modShift
		case "win", "windows", "meta":
			mods |= modWin
		case "":
			return 0, 0, "", false
		default:
			if key != "" {
				return 0, 0, "", false // two keys
			}
			key = strings.ToUpper(p)
		}
	}
	switch {
	case len(key) >= 2 && key[0] == 'F' && isDigits(key[1:]):
		n := atoi(key[1:])
		if n < 1 || n > 24 {
			return 0, 0, "", false
		}
		vk = uint32(0x70 + n - 1) // VK_F1..VK_F24
	case len(key) == 1 && key[0] >= 'A' && key[0] <= 'Z', len(key) == 1 && key[0] >= '0' && key[0] <= '9':
		if mods == 0 {
			return 0, 0, "", false // a letter or number alone would stop typing it
		}
		vk = uint32(key[0])
	default:
		return 0, 0, "", false
	}
	for _, m := range []struct {
		bit  uint32
		name string
	}{{modControl, "Ctrl"}, {modAlt, "Alt"}, {modShift, "Shift"}, {modWin, "Win"}} {
		if mods&m.bit != 0 {
			parts = append(parts, m.name)
		}
	}
	parts = append(parts, key)
	return mods, vk, strings.Join(parts, "+"), true
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		n = n*10 + int(r-'0')
	}
	return n
}
