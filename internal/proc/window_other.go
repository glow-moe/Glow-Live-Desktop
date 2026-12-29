//go:build !windows

package proc

// GameWindow is Windows only.
func GameWindow(Target) (Window, bool) { return Window{}, false }

// WindowNow is Windows only.
func WindowNow(uintptr) (Window, bool) { return Window{}, false }
