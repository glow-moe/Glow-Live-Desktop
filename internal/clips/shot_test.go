package clips

import (
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestAreaOf(t *testing.T) {
	screen := [4]int32{0, 0, 1920, 1080}
	if a, ok := areaOf([4]int32{0, 0, 1920, 1080}, screen); !ok || !a.whole() || a.crop() != "" {
		t.Fatalf("full screen: %+v %v %q", a, ok, a.crop())
	}
	a, ok := areaOf([4]int32{480, 270, 1440, 810}, screen)
	if !ok || a.whole() || a.x != 0.25 || a.y != 0.25 || a.w != 0.5 || a.h != 0.5 {
		t.Fatalf("window: %+v %v", a, ok)
	}
	if a.crop() != "crop=trunc(iw*0.50000/2)*2:trunc(ih*0.50000/2)*2:trunc(iw*0.25000):trunc(ih*0.25000)" {
		t.Fatalf("crop %q", a.crop())
	}
	// Mostly off the screen, or too small to be a game.
	if _, ok := areaOf([4]int32{1700, 0, 2900, 800}, screen); ok {
		t.Fatal("mostly off screen")
	}
	if _, ok := areaOf([4]int32{10, 10, 200, 150}, screen); ok {
		t.Fatal("tiny window")
	}
	// Hanging a bit off the edge: only the part on screen.
	if a, ok := areaOf([4]int32{-100, 0, 1820, 1080}, screen); !ok || a.x != 0 || a.w != 1820.0/1920 {
		t.Fatalf("edge: %+v %v", a, ok)
	}
}

func jpegSize(t *testing.T, p string) (int, int) {
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := jpeg.DecodeConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	return c.Width, c.Height
}

func TestWriteShotAndMark(t *testing.T) {
	ff := FindFFmpeg()
	if ff == "" {
		t.Skip("no ffmpeg")
	}
	ring, dir := t.TempDir(), t.TempDir()
	// Two buffer pieces like the recorder's (mpegts), 2560x1440.
	for i := 0; i < 2; i++ {
		if b, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=2560x1440:rate=30:duration=2",
			"-c:v", "libx264", "-preset", "ultrafast", "-f", "mpegts", filepath.Join(ring, "ring0"+string(rune('0'+i))+".ts")).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	c, err := writeShot(ring, dir, "valorant", "valorant", area{x: 0.25, y: 0.25, w: 0.5, h: 0.5}, time.Date(2026, 12, 15, 20, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	if c.Kind != "shot" || c.Bytes <= 0 {
		t.Fatalf("clip %+v", c)
	}
	if w, h := jpegSize(t, filepath.Join(dir, c.ID+".jpg")); w != 1280 || h != 720 {
		t.Fatalf("cut to the window: %dx%d", w, h)
	}
	// It's in the gallery with the clips, as a screenshot.
	got := list(dir)
	if len(got) != 1 || got[0].Kind != "shot" || got[0].ID != c.ID {
		t.Fatalf("list %+v", got)
	}
	// The copy that leaves the PC: at most 1080 tall, the logo on it.
	full := filepath.Join(dir, "full.jpg")
	if _, err := writeShot(ring, t.TempDir(), "valorant", "valorant", area{w: 1, h: 1}, time.Now()); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(ring, "ring01.ts")
	if b, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-y", "-i", src, "-frames:v", "1", "-q:v", "2", full).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	out := filepath.Join(dir, "marked.jpg")
	if err := markShot(ff, full, out, mark{logo: logoFile(), name: "melocet"}); err != nil {
		t.Fatal(err)
	}
	if w, h := jpegSize(t, out); w != 1920 || h != 1080 {
		t.Fatalf("marked: %dx%d", w, h)
	}
	if dst := os.Getenv("GLOW_SHOT_FRAME"); dst != "" {
		_ = copyFile(out, dst)
	}
}
