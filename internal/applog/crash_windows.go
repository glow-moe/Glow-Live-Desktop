package applog

import (
	"os"

	"golang.org/x/sys/windows"
)

// crashFile keeps the file open: a file nobody holds is closed by Go in time.
var crashFile *os.File

// crashToStderr makes f this process's standard error, where Go writes every
// fatal error. debug.SetCrashOutput alone misses one that happens in Windows'
// or the window's own code (an access violation in a DLL): that trace only
// goes to standard error.
func crashToStderr(f *os.File) bool {
	crashFile = f
	return windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd())) == nil
}

// ExeBase is where Windows loaded the app, to read a crash's addresses by.
func ExeBase() uintptr {
	var h windows.Handle
	if windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &h) != nil {
		return 0
	}
	return uintptr(h)
}
