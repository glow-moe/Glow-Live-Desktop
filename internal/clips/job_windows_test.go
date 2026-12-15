package clips

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// An ffmpeg the app started goes when the app is killed (job object). The
// test runs itself as the "app", which starts a long child and is killed.
func TestJobKillsChild(t *testing.T) {
	if os.Getenv("GLOW_JOB_PARENT") == "1" {
		child := exec.Command("ping", "-n", "120", "127.0.0.1")
		if err := child.Start(); err != nil {
			fmt.Println("ERR", err)
			os.Exit(1)
		}
		tieToApp(child)
		fmt.Println("CHILD", child.Process.Pid)
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	parent := exec.Command(os.Args[0], "-test.run=^TestJobKillsChild$")
	parent.Env = append(os.Environ(), "GLOW_JOB_PARENT=1")
	out, _ := parent.StdoutPipe()
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	pid := 0
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && f[0] == "CHILD" {
			pid, _ = strconv.Atoi(f[1])
			break
		}
	}
	if pid == 0 {
		t.Fatal("no child")
	}
	_ = parent.Process.Kill() // like Task Manager
	_ = parent.Wait()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // already gone
	}
	defer windows.CloseHandle(h)
	if ev, _ := windows.WaitForSingleObject(h, 3000); ev != windows.WAIT_OBJECT_0 {
		_ = exec.Command("taskkill", "/F", "/PID", strconv.Itoa(pid)).Run()
		t.Fatal("the child outlived the app")
	}
}
