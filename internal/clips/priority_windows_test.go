//go:build windows

package clips

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

// ffmpeg runs below normal priority, so a busy PC gives the game the CPU first.
func TestFFmpegBelowNormal(t *testing.T) {
	ff := FindFFmpeg()
	if ff == "" {
		t.Skip("no ffmpeg")
	}
	cmd := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-re", "-f", "lavfi", "-i", "nullsrc=duration=2", "-f", "null", "-")
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	r, _, _ := kernel32.NewProc("GetPriorityClass").Call(uintptr(h))
	if r != 0x00004000 {
		t.Fatalf("priority class %#x, want below normal", r)
	}
}
