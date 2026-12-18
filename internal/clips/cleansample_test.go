package clips

import (
	"math"
	"testing"
)

func TestCleanSample(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for _, c := range []struct {
		in, want float32
		ok       bool
	}{{0.25, 0.25, true}, {-0.5, -0.5, true}, {3, 1, true}, {-3, -1, true}, {nan, 0, false}, {inf, 0, false}, {-inf, 0, false}} {
		if got, ok := cleanSample(c.in); got != c.want || ok != c.ok {
			t.Errorf("cleanSample(%v) = %v %v, want %v %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
