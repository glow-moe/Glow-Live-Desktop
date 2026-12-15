package clips

import (
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ffmpeg goes with the app. Without this, an app killed from Task Manager
// (or crashing) leaves its recorder running, grabbing the screen for hours
// (seen 12-15: four left over from builds swapped by force). Every ffmpeg
// this app starts joins one job that Windows closes, and kills, when the app
// is gone, however it went.
var (
	jobOnce sync.Once
	job     windows.Handle
)

func appJob() windows.Handle {
	jobOnce.Do(func() {
		h, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			return
		}
		var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			_ = windows.CloseHandle(h)
			return
		}
		job = h
	})
	return job
}

// tieToApp puts a started process in the app's job (best effort).
func tieToApp(cmd *exec.Cmd) {
	j := appJob()
	if j == 0 || cmd.Process == nil {
		return
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(p)
	_ = windows.AssignProcessToJobObject(j, p)
}
