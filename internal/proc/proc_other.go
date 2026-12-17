//go:build !windows && !darwin

// Package proc answers "is this game's client open?" from the process list
// (Roblox, Fortnite), without opening or touching the process.
package proc

// Running is Windows only; the games it's asked about are Windows only too.
func Running(...string) bool { return false }

// Names is Windows and macOS only.
func Names() map[string]bool { return nil }

// WindowTitles is Windows only.
func WindowTitles(...string) []string { return nil }
