package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/minio/selfupdate"
)

const downloadBase = "https://github.com/glow-moe/Glow-Live-Desktop/releases/download"

// assetName is the versionless binary published for this OS on every release.
func assetName() string {
	if runtime.GOOS == "windows" {
		return "glow-live-windows-x64.exe"
	}
	// One universal binary (Apple Silicon + Intel); the update swaps the one
	// inside glow L!VE.app/Contents/MacOS.
	if runtime.GOOS == "darwin" {
		return "glow-live-macos"
	}
	return "glow-live-linux-x64"
}

// releaseLine is our file's entry in one of GitHub's per-release lists:
// SHA256SUMS ("<hex>  <file>") or SHA256SUMS.sig ("<base64>  <file>").
func releaseLine(tag, list string) (string, error) {
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Get(fmt.Sprintf("%s/%s/%s", downloadBase, tag, list))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", list, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return "", err
	}
	name := assetName()
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == name {
			return f[0], nil
		}
	}
	return "", errors.New(list + " doesn't list " + name)
}

// expectedSHA is the hex hash our file of release `tag` must have.
func expectedSHA(tag string) (string, error) {
	sha := ""
	if f, ok := hostedFor(tag); ok {
		sha = f.SHA256
	} else {
		var err error
		if sha, err = releaseLine(tag, "SHA256SUMS"); err != nil {
			return "", err
		}
	}
	sha = strings.ToLower(sha)
	if !shaRE.MatchString(sha) {
		return "", errors.New("bad checksum")
	}
	return sha, nil
}

// expectedSig is the update key's signature of our file of release `tag`.
func expectedSig(tag string) (string, error) {
	if f, ok := hostedFor(tag); ok {
		return f.Sig, nil
	}
	return releaseLine(tag, "SHA256SUMS.sig")
}

// Apply downloads the release binary for `tag`, checks it (see fetch) and swaps
// the running executable in place. minio's selfupdate handles the Windows
// "can't overwrite a running exe" dance (rename aside, write new, roll back on
// failure).
func Apply(tag string) error {
	dir, err := os.MkdirTemp("", "glow-live-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, assetName())
	sha, err := fetch(tag, file)
	if err != nil {
		return err
	}
	sum, err := hex.DecodeString(sha)
	if err != nil {
		return err
	}
	in, err := os.Open(file)
	if err != nil {
		return err
	}
	defer in.Close()
	// The checksum again: what gets installed is what was just checked.
	return selfupdate.Apply(in, selfupdate.Options{Checksum: sum})
}

// Download fetches the release binary for `tag` to dst (a new release folder,
// see internal/install), checked (see fetch) before it lands: a half, wrong or
// foreign download never becomes dst.
func Download(tag, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".new"
	_, err := fetch(tag, tmp)
	if err == nil {
		err = os.Chmod(tmp, 0o755) // Linux starts only files marked executable
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// verify is verifyOurs (a var so tests can stand in for it).
var verify = verifyOurs

// fetch downloads release `tag`'s binary to path and checks it: whole (its
// SHA256) and ours (its signature, see verify.go). Returns the SHA256.
func fetch(tag, path string) (string, error) {
	if !strings.HasPrefix(tag, "v") {
		return "", errors.New("bad release tag")
	}
	sha, err := expectedSHA(tag)
	if err != nil {
		return "", err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Get(assetURL(tag))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download: %s", resp.Status)
	}
	out, err := os.Create(path)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), io.LimitReader(resp.Body, 200<<20))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if hex.EncodeToString(h.Sum(nil)) != sha {
		return "", errors.New("checksum mismatch")
	}
	return sha, verify(path, tag, sha)
}

// Relaunch starts the freshly-swapped binary and exits this process. The new
// copy gets --relaunch so it waits for this one to release the single-instance
// lock (see cmd/gui/main.go), plus any extra flags (--hidden for an automatic
// update, so it comes back in the tray). Does not return on success.
func Relaunch(extra ...string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if err := exec.Command(exe, append([]string{"--relaunch"}, extra...)...).Start(); err != nil {
		return
	}
	os.Exit(0)
}
