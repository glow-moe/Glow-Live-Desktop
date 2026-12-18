package clips

import "math"

// cleanSample is a sound value ffmpeg's encoder takes: -1..1, and silence for
// one that isn't a number. Some mic drivers send those now and then, and a
// single one ends ffmpeg, the picture with it (12-19). ok is false for one.
func cleanSample(v float32) (out float32, ok bool) {
	f := float64(v)
	switch {
	case math.IsNaN(f) || math.IsInf(f, 0):
		return 0, false
	case v > 1:
		return 1, true
	case v < -1:
		return -1, true
	}
	return v, true
}
