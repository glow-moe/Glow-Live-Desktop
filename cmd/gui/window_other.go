//go:build !linux && !windows

package main

import "unsafe"

// moveBottomRight is a no-op on the remaining platforms (macOS corner-parking
// would use its own window APIs). Linux and Windows have real implementations.
func moveBottomRight(win unsafe.Pointer, w, h int) {}

// darkTitle: no-op here.
func darkTitle(win unsafe.Pointer, on bool) {}

// centerWindow: no-op here too.
func centerWindow(win unsafe.Pointer) {}

// fullWindow: the page's own full screen is enough here.
func fullWindow(win unsafe.Pointer, on bool) {}
