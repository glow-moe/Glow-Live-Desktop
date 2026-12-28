package clips

import (
	"math"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLoudGain(t *testing.T) {
	for _, c := range []struct{ lufs, want float64 }{
		{-38, 20}, {-50, 26}, {-19, 0}, {-10, 0}, {-70, 0}, {-22, 4},
	} {
		if got := loudGain(c.lufs); math.Abs(got-c.want) > 0.01 {
			t.Errorf("loudGain(%v) = %v, want %v", c.lufs, got, c.want)
		}
	}
}

// A quiet clip's copy comes out louder, a loud one's stays, and one without
// sound still gets its copy.
func TestMake720Loud(t *testing.T) {
	ff := FindFFmpeg()
	if ff == "" {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	for _, c := range []struct {
		name, vol string
		up        bool
	}{{"quiet", "-18dB", true}, {"loud", "6dB", false}, {"none", "", false}} {
		src, out := filepath.Join(dir, c.name+".mp4"), filepath.Join(dir, c.name+"-out.mp4")
		args := []string{"-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=30:duration=4"}
		if c.vol != "" {
			args = append(args, "-f", "lavfi", "-i", "sine=duration=4", "-af", "volume="+c.vol, "-c:a", "aac")
		}
		if b, err := exec.Command(ff, append(args, "-c:v", "libx264", "-preset", "ultrafast", src)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		if err := make720(ff, src, out, mark{}, 0, 0, false); err != nil {
			t.Fatal(c.name, err)
		}
		was, had := loudness(ff, src, nil, "65")
		now, has := loudness(ff, out, nil, "65")
		if had != has || had != (c.vol != "") {
			t.Fatalf("%s: sound before %v, after %v", c.name, had, has)
		}
		if c.up && math.Abs(now-loudTarget) > 1.5 {
			t.Errorf("%s: %v came out %v, want about %v", c.name, was, now, loudTarget)
		}
		if !c.up && had && math.Abs(now-was) > 1 {
			t.Errorf("%s: %v came out %v, want the same", c.name, was, now)
		}
	}
}
