//go:build !windows && !linux

package main

import "unsafe"

// enableCloseToTray has native implementations on Windows and Linux; elsewhere
// the close button behaves normally.
func enableCloseToTray(win unsafe.Pointer) {}

// hideToTray is a no-op off Windows (no tray to hide into).
func hideToTray(win unsafe.Pointer) {}

// startInTray is a no-op where there is no tray.
func startInTray(win unsafe.Pointer) {}

// trayUpdate is a no-op where there is no tray.
func trayUpdate(line string, alert, hasProfile, dcHidden, inGame, profHidden bool) {}

// trayNotify: clips (the only notice) record on Windows only.
func trayNotify(title, text string) {}
