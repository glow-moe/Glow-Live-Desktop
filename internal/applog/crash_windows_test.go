package applog

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// Both kinds of crash leave a trace, once: a Go panic, and an access violation
// outside Go (which SetCrashOutput never sees).
func TestCrashesLeaveATrace(t *testing.T) {
	switch os.Getenv("GLOW_TEST_CRASH") {
	case "go":
		CatchCrashes()
		go func() { panic("test panic") }()
		select {}
	case "native":
		CatchCrashes()
		runtime.GC() // hours of running: the file has to stay open
		runtime.GC()
		p := syscall.NewLazyDLL("msvcrt.dll").NewProc("memset")
		_, _, _ = p.Call(8, 1, 64)
		return
	}
	for kind, want := range map[string]string{"go": "test panic", "native": "Exception 0xc0000005"} {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=TestCrashesLeaveATrace")
		cmd.Env = append(os.Environ(), "GLOW_TEST_CRASH="+kind, "APPDATA="+dir)
		if err := cmd.Run(); err == nil {
			t.Fatalf("%s: did not crash", kind)
		}
		var log string
		_ = filepath.WalkDir(dir, func(p string, _ os.DirEntry, _ error) error {
			if filepath.Base(p) == "crash.log" {
				b, _ := os.ReadFile(p)
				log = string(b)
			}
			return nil
		})
		if strings.Count(log, want) != 1 {
			t.Errorf("%s: crash.log = %.400q", kind, log)
		}
	}
}
