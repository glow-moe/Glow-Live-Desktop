//go:build darwin

package proc

import (
	"os/exec"
	"strings"
)

// Names lists the running processes' executable names, lowercase.
func Names() map[string]bool {
	out, err := exec.Command("/bin/ps", "-axco", "comm=").Output()
	if err != nil {
		return nil
	}
	names := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if n := strings.TrimSpace(line); n != "" {
			names[strings.ToLower(n)] = true
		}
	}
	return names
}

// Running reports whether a process with one of these names is running. macOS
// has no /proc and no Toolhelp snapshot; ps -c lists each process's executable
// name, which is what the callers pass ("RobloxPlayer").
func Running(names ...string) bool {
	out, err := exec.Command("/bin/ps", "-axco", "comm=").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		name := strings.TrimSpace(line)
		for _, n := range names {
			if strings.EqualFold(name, n) {
				return true
			}
		}
	}
	return false
}

// WindowTitles is Windows only.
func WindowTitles(...string) []string { return nil }

// FullscreenFront is Windows only.
func FullscreenFront() (uint32, string, bool) { return 0, "", false }

// ExeOf is Windows only.
func ExeOf(uint32) string { return "" }
