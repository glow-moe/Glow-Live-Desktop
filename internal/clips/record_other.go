//go:build !windows

package clips

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/glow-moe/glow-collector/internal/proc"
)

const exeSuffix = ""

// Supported: only Windows records for now.
func Supported() bool { return false }

// DefaultDir is ~/Videos/glow-live-clips.
func DefaultDir() string {
	home, _ := os.UserHomeDir()
	return defaultIn(filepath.Join(home, "Videos"))
}

func hideWindow(*exec.Cmd) {}

func startRecorder(string, string, map[string]bool, soundPick, string, *proc.Window) (recorder, error) {
	return nil, errors.New("clips record on Windows only")
}

func registerHotkey(string, func()) (func(), string, error) {
	return nil, "", errors.New("no clip key here")
}

// PickFolder: no folder dialog here.
func PickFolder(string) (string, bool) { return "", false }

// CopyFile: no file clipboard here.
func CopyFile(string) error { return errors.New("copying a file isn't here yet") }

// AudioDevices: no sound devices to pick here.
func AudioDevices() ([]AudioDevice, []AudioDevice, error) { return nil, nil, nil }

func procCost(int) (uint64, uint64, bool) { return 0, 0, false }
func selfPID() int                        { return 0 }
func procMem(int) (uint64, uint64, bool)  { return 0, 0, false }
func freeRAM() uint64                     { return 0 }

func clickSound()                  {}
func shotSound()                   {}
func showToast(title, line string) {}
