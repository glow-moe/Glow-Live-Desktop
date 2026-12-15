package clips

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// freeBytes is the space free on the drive dir is on (-1: unknown). A folder
// that doesn't exist yet asks its drive.
func freeBytes(dir string) int64 {
	p := dir
	for p != "" {
		if _, err := os.Stat(p); err == nil {
			break
		}
		up := filepath.Dir(p)
		if up == p {
			break
		}
		p = up
	}
	if p == "" {
		return -1
	}
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return -1
	}
	var free, total, all uint64
	if windows.GetDiskFreeSpaceEx(name, &free, &total, &all) != nil {
		return -1
	}
	return int64(free)
}
