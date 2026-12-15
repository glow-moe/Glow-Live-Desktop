//go:build !windows

package clips

// sampleFocus: nothing records here, so nothing is ever clean.
func sampleFocus() (pid uint32, full bool) { return 0, false }

// shotArea: no screenshots here.
func shotArea() (area, bool) { return area{}, false }
