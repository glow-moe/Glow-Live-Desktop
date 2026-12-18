//go:build windows

package main

import "testing"

func TestWidgetSpotStaysWholeOnScreen(t *testing.T) {
	full := [4]int{0, 0, 1920, 1040}
	for _, c := range []struct {
		name         string
		work         [4]int
		w, h         int
		moved        bool
		wantX, wantY int
		x, y         int
	}{
		{"corner", full, 356, 479, false, 0, 0, 1548, 509},
		{"corner at 150% scaling", full, 532, 716, false, 0, 0, 1372, 272},
		{"stays where it was put", full, 532, 716, true, 300, 200, 300, 200},
		{"let go past the right and bottom", full, 532, 716, true, 1800, 900, 1388, 324},
		{"let go past the left and top", full, 532, 716, true, -200, -50, 0, 0},
		{"second screen on the left", [4]int{-1920, 0, 0, 1040}, 532, 716, true, -1500, 100, -1500, 100},
		{"taller than the screen keeps its title bar", [4]int{0, 0, 1024, 600}, 532, 716, false, 0, 0, 476, 0},
	} {
		if x, y := widgetSpot(c.work, c.w, c.h, c.moved, c.wantX, c.wantY); x != c.x || y != c.y {
			t.Errorf("%s: %d,%d, want %d,%d", c.name, x, y, c.x, c.y)
		}
	}
}
