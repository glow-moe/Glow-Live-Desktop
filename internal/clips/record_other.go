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

// DefaultDir is ~/Videos/Glow L!VE Clips.
func DefaultDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Videos", "Glow L!VE Clips")
}

func hideWindow(*exec.Cmd) {}

func startRecorder(string, string, bool) (recorder, error) {
	return nil, errors.New("clips record on Windows only")
}

func registerHotkey(func()) (func(), string, error) {
	return nil, "", errors.New("no clip key here")
}
