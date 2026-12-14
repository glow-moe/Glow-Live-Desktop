package clips

import (
	"math"
	"testing"
)

// A 1 kHz tone at 44.1 kHz comes out a 1 kHz tone at 48 kHz, run after run.
func TestResampler(t *testing.T) {
	r := resampler{from: 44100, to: 48000}
	var phase float64
	src := func(n int) [][2]float32 {
		out := make([][2]float32, n)
		for i := range out {
			v := float32(math.Sin(phase))
			out[i] = [2]float32{v, v}
			phase += 2 * math.Pi * 1000 / 44100
		}
		return out
	}
	var got []float32
	for run := 0; run < 100; run++ {
		need := r.need(480)
		for _, f := range r.run(src(need), 480) {
			got = append(got, f[0])
		}
	}
	if len(got) != 48000 {
		t.Fatalf("frames %d", len(got))
	}
	// Count zero crossings over the second: ~2000 for 1 kHz.
	cross := 0
	for i := 1; i < len(got); i++ {
		if (got[i-1] < 0) != (got[i] < 0) {
			cross++
		}
	}
	if cross < 1990 || cross > 2010 {
		t.Fatalf("crossings %d, want ~2000", cross)
	}
	if len(r.pending) > 4 {
		t.Fatalf("input piling up: %d", len(r.pending))
	}
}
