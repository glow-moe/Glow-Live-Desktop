package update

import (
	"os"
	"path/filepath"
	"testing"
)

// Against a release build we signed; skipped where there's none (CI).
func TestSignedByUs(t *testing.T) {
	builds, _ := filepath.Glob("../../dist/release-v*/glow-live-windows-x64.exe")
	if len(builds) == 0 {
		t.Skip("no signed build here")
	}
	ours := builds[len(builds)-1]
	if err := verifyOurs(ours, "", ""); err != nil {
		org, e := signerOrg(ours)
		t.Fatalf("our own build was refused: org %q, %v", org, e)
	}
	b, err := os.ReadFile(ours)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 1
	changed := filepath.Join(t.TempDir(), "changed.exe")
	if err := os.WriteFile(changed, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if verifyOurs(changed, "", "") == nil {
		t.Error("a build changed after signing got through")
	}
	// As the updater names it while it's being checked.
	dl := filepath.Join(t.TempDir(), "glow-live.exe.new")
	b[len(b)/2] ^= 1
	if err := os.WriteFile(dl, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyOurs(dl, "", ""); err != nil {
		t.Error("the .new name was refused:", err)
	}
}

// Someone else's valid signature isn't ours.
func TestSignedBySomeoneElse(t *testing.T) {
	for _, p := range []string{`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, `C:\Program Files\Go\bin\go.exe`, `C:\Program Files\GitHub CLI\gh.exe`} {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		org, err := signerOrg(p)
		t.Logf("%s: %q %v", filepath.Base(p), org, err)
		if verifyOurs(p, "", "") == nil {
			t.Errorf("%s got through", p)
		}
	}
	self, _ := os.Executable()
	if verifyOurs(self, "", "") == nil {
		t.Error("an unsigned build got through")
	}
}
