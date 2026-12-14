//go:build !windows

package clips

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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

func startRecorder(string, string, bool) (recorder, error) {
	return nil, errors.New("clips record on Windows only")
}

func registerHotkey(func()) (func(), string, error) {
	return nil, "", errors.New("no clip key here")
}

// PickFolder: no folder dialog here.
func PickFolder(string) (string, bool) { return "", false }
