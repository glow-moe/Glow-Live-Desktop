package clips

import "testing"

func TestParseKey(t *testing.T) {
	for in, want := range map[string]string{"Alt+F8": "Alt+F8", "f5": "F5", "shift+ctrl+k": "Ctrl+Shift+K", "F12": "F12", "Win+Alt+9": "Alt+Win+9", "insert": "Insert", "`": "`", "Ctrl+PageUp": "Ctrl+PageUp"} {
		_, _, got, ok := ParseKey(in)
		if !ok || got != want {
			t.Errorf("ParseKey(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "K", "Ctrl+", "Ctrl+K+L", "F25", "F0", "Alt+Tab", "Ctrl+Space"} {
		if _, _, _, ok := ParseKey(bad); ok {
			t.Errorf("ParseKey(%q) should be refused", bad)
		}
	}
	if m, vk, _, _ := ParseKey("Alt+F8"); m != modAlt || vk != 0x77 {
		t.Errorf("Alt+F8 = %x %x", m, vk)
	}
}
