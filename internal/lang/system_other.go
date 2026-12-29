//go:build !windows

package lang

import (
	"os"
	"strings"
)

// System is the languages this PC is set to show, the first one first.
func System() []string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v, _, _ := strings.Cut(os.Getenv(k), "."); v != "" && v != "C" && v != "POSIX" {
			return []string{strings.ReplaceAll(v, "_", "-")}
		}
	}
	return nil
}
