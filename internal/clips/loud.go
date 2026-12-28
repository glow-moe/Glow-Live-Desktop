package clips

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
)

// A clip holds what the game puts out, so a game turned down in its own
// settings makes a clip nobody else can hear well. The copy that leaves this
// PC is made louder; the clip on this PC stays as it was recorded.
const (
	loudTarget = -18.0 // LUFS, where a quiet clip ends up
	loudMax    = 26.0  // dB: more than this would mostly bring up hiss
	loudMin    = 2.0   // dB: closer than this is loud enough as it is
	loudSilent = -60.0 // LUFS: under this there's nothing to hear
)

var loudRe = regexp.MustCompile(`(?m)^\s*I:\s*(-?[0-9.]+) LUFS`)

// loudness is how loud the clip's sound is, in LUFS, over dur seconds from
// where cut starts. False without sound, or when ffmpeg can't tell.
func loudness(ff, src string, cut []string, dur string) (float64, bool) {
	args := append([]string{"-hide_banner", "-nostats"}, cut...)
	args = append(args, "-i", src, "-t", dur, "-map", "0:a:0", "-af", "ebur128", "-f", "null", "-")
	b, err := run(ff, args...)
	if err != nil {
		return 0, false
	}
	m := loudRe.FindAllSubmatch(b, -1)
	if len(m) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(string(m[len(m)-1][1]), 64)
	return v, err == nil
}

// loudGain is how many dB a clip this loud goes up. It never goes down.
func loudGain(lufs float64) float64 {
	if lufs < loudSilent || loudTarget-lufs < loudMin {
		return 0
	}
	return math.Min(loudTarget-lufs, loudMax)
}

// loudFilter raises the sound and keeps its peaks from crackling.
func loudFilter(gain float64) []string {
	if gain <= 0 {
		return nil
	}
	return []string{"-af", fmt.Sprintf("volume=%.1fdB,alimiter=limit=0.84:level=false", gain)}
}
