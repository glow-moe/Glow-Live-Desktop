package clips

import (
	"errors"
	"fmt"
	"testing"
)

func TestAgain(t *testing.T) {
	quiet, no := fmt.Errorf("NVIDIA NVENC: %w", errQuiet), errors.New("NVIDIA NVENC: Cannot load nvcuda.dll")
	for name, c := range map[string]struct {
		answers []error
		open    bool
		want    error
		tries   int
	}{
		"works":                      {[]error{nil}, true, nil, 1},
		"quiet once, then works":     {[]error{quiet, nil}, true, nil, 2},
		"quiet every time":           {[]error{quiet, quiet, quiet, nil}, true, quiet, 3},
		"says why: no second chance": {[]error{no, nil}, true, no, 1},
		"the window closed":          {[]error{quiet, nil}, false, errStill, 1},
	} {
		n := 0
		err := again(func() error { n++; return c.answers[n-1] }, func() bool { return c.open }, 0)
		if !errors.Is(err, c.want) || n != c.tries {
			t.Errorf("%s: %v after %d", name, err, n)
		}
	}
}
