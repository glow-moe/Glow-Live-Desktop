//go:build !windows

package clips

func freeBytes(string) int64 { return -1 }
