//go:build windows

package clips

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"testing"
	"time"
)

// TestAudioLive lists the sound devices and mixes 2 seconds of the default
// output and mic. Manual only: GLOW_CLIPS_LIVE=1 (no picture is recorded).
func TestAudioLive(t *testing.T) {
	if os.Getenv("GLOW_CLIPS_LIVE") != "1" {
		t.Skip("manual")
	}
	outs, mics, err := AudioDevices()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range outs {
		t.Logf("out: %q default=%v", d.Name, d.Default)
	}
	for _, d := range mics {
		t.Logf("mic: %q default=%v", d.Name, d.Default)
	}
	s, err := openSound(true, "", "default")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("rate %d, game %v, mic %v", s.rate, s.game != nil, s.mic != nil)
	if s.mic != nil {
		t.Logf("mic rate %d channels %d", s.mic.rate, s.mic.channels)
	}
	var buf bytes.Buffer
	go s.pump(&buf)
	time.Sleep(2 * time.Second)
	s.close()
	time.Sleep(50 * time.Millisecond)
	frames := buf.Len() / 8
	var peak float64
	for i := 0; i+4 <= buf.Len(); i += 4 {
		v := math.Abs(float64(math.Float32frombits(binary.LittleEndian.Uint32(buf.Bytes()[i:]))))
		if v > peak {
			peak = v
		}
	}
	t.Logf("%d frames in 2 s (want ~%d), peak %.3f", frames, 2*s.rate, peak)
	if frames < s.rate*18/10 || frames > s.rate*22/10 {
		t.Fatalf("mixer off the clock: %d frames", frames)
	}
}
