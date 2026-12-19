//go:build windows

package clips

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

// The work that can wait runs below normal priority, so a busy PC gives the
// game the CPU first; the recording runs at normal, or it gets no turns.
func TestFFmpegPriority(t *testing.T) {
	ff := FindFFmpeg()
	if ff == "" {
		t.Skip("no ffmpeg")
	}
	for _, c := range []struct {
		name string
		hide func(*exec.Cmd)
		want uintptr
	}{{"clip work", hideWindow, 0x00004000}, {"recording", hideRecorder, 0x00000020}} {
		cmd := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-re", "-f", "lavfi", "-i", "nullsrc=duration=2", "-f", "null", "-")
		c.hide(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(cmd.Process.Pid))
		if err != nil {
			t.Fatal(err)
		}
		r, _, _ := kernel32.NewProc("GetPriorityClass").Call(uintptr(h))
		_ = windows.CloseHandle(h)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if r != c.want {
			t.Errorf("%s: priority class %#x, want %#x", c.name, r, c.want)
		}
	}
}
