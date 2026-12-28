//go:build !windows

package applog

import "os"

func crashToStderr(*os.File) bool { return false }

// ExeBase is only known on Windows.
func ExeBase() uintptr { return 0 }
