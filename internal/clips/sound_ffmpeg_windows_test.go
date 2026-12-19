//go:build windows

package clips

import (
	"os/exec"
	"strings"
	"testing"
)

// The ffmpeg on this PC takes the sound the way the recorder sends it. Run it
// with the build the app downloads first on PATH too (getffmpeg.go): 9.0 took
// an option that 9.1 ends on, and only the members' PCs had 9.1.
func TestFFmpegTakesTheSound(t *testing.T) {
	ff := FindFFmpeg()
	if ff == "" {
		t.Skip("no ffmpeg here")
	}
	if b, err := exec.Command(ff, "-version").Output(); err == nil {
		t.Log(strings.SplitN(string(b), " Copyright", 2)[0])
	}
	for _, rate := range []int{44100, 48000, 96000, 192000} {
		if err := probeSound(ff, "f32le", rate, 2); err != nil {
			t.Errorf("%d Hz: %v", rate, err)
		}
	}
	if probeSound(ff, "no-such-format", 48000, 2) == nil {
		t.Error("a sound ffmpeg can't read passed")
	}
}
