//go:build !windows

package clips

// hidePath: a name starting with a dot is hidden already.
func hidePath(string) {}
