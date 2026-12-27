//go:build !windows

package fortnite

import "os"

func openShared(path string) (*os.File, error) { return os.Open(path) }
