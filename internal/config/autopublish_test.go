package config

import (
	"os"
	"path/filepath"
	"testing"
)

// Publishing right away is on for new members; someone who said yes to Clips
// while the card promised "only you see them" keeps that until they change it.
func TestAutoPublishDefault(t *testing.T) {
	dir := t.TempDir()
	for _, k := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(k, dir)
	}
	p, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	for body, want := range map[string]bool{
		`{}`:                    true,
		`{"clipsConsent":true}`: false,
		`{"clipsConsent":true,"clipsAutoPublish":true}`: true,
		`{"clipsAutoPublish":false}`:                    false,
	} {
		_ = os.WriteFile(p, []byte(body), 0o600)
		if c, err := Load(); err != nil || c.ClipsAutoPublish != want {
			t.Errorf("%s: %v %v, want %v", body, c.ClipsAutoPublish, err, want)
		}
	}
}
