//go:build windows

package clips

import "golang.org/x/sys/windows"

// hidePath marks a file or folder hidden, so Explorer leaves it out.
func hidePath(p string) {
	if u, err := windows.UTF16PtrFromString(p); err == nil {
		_ = windows.SetFileAttributes(u, windows.FILE_ATTRIBUTE_HIDDEN)
	}
}
