//go:build windows

package clips

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// GLOW_TOAST_LIVE=<dir>: shows the note and grabs the screen twice, once
// with the note let into captures (to see it) and once kept out (as the app
// runs it), as <dir>/toast-shown.png and toast-hidden.png (manual).
func TestToastLive(t *testing.T) {
	dir := os.Getenv("GLOW_TOAST_LIVE")
	if dir == "" {
		t.Skip("manual")
	}
	ff := FindFFmpeg()
	if ff == "" {
		t.Skip("no ffmpeg")
	}
	grab := func(name string) {
		if b, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "ddagrab=output_idx=0:framerate=10,hwdownload,format=bgra", "-frames:v", "1", dir+"/"+name).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
	}
	showToast("Clip saved", "The last 15 seconds, in your clips")
	time.Sleep(600 * time.Millisecond)
	toast.mu.Lock()
	h := toast.hwnd
	toast.mu.Unlock()
	if h == 0 {
		t.Fatal("no window")
	}
	procSetWindowDisplayAffinity.Call(h, 0)
	time.Sleep(300 * time.Millisecond)
	grab("toast-shown.png")
	procSetWindowDisplayAffinity.Call(h, wdaExcludeCapture)
	time.Sleep(300 * time.Millisecond)
	grab("toast-hidden.png")
}
