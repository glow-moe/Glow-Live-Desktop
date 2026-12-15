package clips

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMake720Cut: a cut, muted copy with the logo and glow.moe/<name> comes
// out 720p, the cut's length, without sound.
func TestMake720Cut(t *testing.T) {
	ff := FindFFmpeg()
	if ff == "" {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	if b, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=30:duration=6",
		"-f", "lavfi", "-i", "sine=duration=6", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest", src).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	out := filepath.Join(dir, "out.mp4")
	if err := make720(ff, src, out, mark{logo: logoFile(), name: cleanName("Melocet!")}, 1, 4, true); err != nil {
		t.Fatal(err)
	}
	probe, _ := exec.Command(ff, "-hide_banner", "-i", out).CombinedOutput()
	p := string(probe)
	if !strings.Contains(p, "x720") || strings.Contains(p, "Audio:") || !strings.Contains(p, "Duration: 00:00:03") {
		t.Fatalf("copy:\n%s", p)
	}
	if dst := os.Getenv("GLOW_MARK_FRAME"); dst != "" {
		_ = exec.Command(ff, "-hide_banner", "-loglevel", "error", "-y", "-ss", "1", "-i", out, "-frames:v", "1", dst).Run()
	}
}

func TestCutSpan(t *testing.T) {
	for _, c := range []struct {
		cut      Cut
		from, to float64
	}{
		{Cut{}, 0, 20}, {Cut{From: 3, To: 12}, 3, 12}, {Cut{From: 5}, 5, 20}, {Cut{From: 30, To: 50}, 0, 20}, {Cut{From: 10, To: 10.5}, 0, 20}, {Cut{From: 10, To: 12}, 0, 20}, {Cut{From: 10, To: 13}, 10, 13},
	} {
		if f, to := c.cut.span(20); f != c.from || to != c.to {
			t.Errorf("%+v → %v..%v, want %v..%v", c.cut, f, to, c.from, c.to)
		}
	}
	if cleanName("Mel o'cet:x") != "melocetx" {
		t.Errorf("cleanName: %q", cleanName("Mel o'cet:x"))
	}
}

func TestWatermarkOffForNow(t *testing.T) {
	if m := clipMark("melocet"); watermarkOn || m.logo != "" || m.name != "" {
		t.Fatalf("the watermark should be off for now: %+v", m)
	}
}
