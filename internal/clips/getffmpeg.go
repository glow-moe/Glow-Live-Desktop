package clips

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glow-moe/glow-collector/internal/applog"
)

// ffmpeg for members who don't have it: the first time clips are on and it
// isn't on the PC, the app fetches one pinned build (Gyan's "essentials"
// for Windows, the build gyan.dev publishes, from its GitHub release) and
// keeps ffmpeg.exe in %APPDATA%\glow-collector\ffmpeg, where FindFFmpeg
// looks. The zip must be exactly this size and hash, or nothing is kept.
// Its license goes beside it (GPLv3, LICENSE.txt).
const (
	ffmpegURL     = "https://github.com/GyanD/codexffmpeg/releases/download/9.1/ffmpeg-9.1-essentials_build.zip"
	ffmpegSHA256  = "b9bbbb3acece000cbeec994f856649354e52c773807841e78908374b24d658fd"
	ffmpegZipSize = 119467219
	// A try that didn't work waits this long before the next one on its own
	// (Try again in the window goes now).
	ffmpegRetry = 10 * time.Minute
)

// FFmpegGet is the download, for the window: running (with how far), or why
// the last try didn't work.
type FFmpegGet struct {
	Busy bool   `json:"busy"`
	Pct  int    `json:"pct"`
	Err  string `json:"err,omitempty"`
}

// ffmpegHome is where the app keeps its own ffmpeg.
func ffmpegHome() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "glow-collector", "ffmpeg")
}

// GetFFmpeg starts the download when ffmpeg isn't on this PC (now is true
// for Try again; otherwise a failed try waits ffmpegRetry).
func (m *Manager) GetFFmpeg(now bool) {
	if !Supported() || FindFFmpeg() != "" {
		return
	}
	m.mu.Lock()
	if m.ffget.Busy || (!now && time.Since(m.ffgetAt) < ffmpegRetry) {
		m.mu.Unlock()
		return
	}
	m.ffget = FFmpegGet{Busy: true}
	m.ffgetAt = time.Now()
	m.mu.Unlock()
	go func() {
		err := fetchFFmpeg(ffmpegURL, ffmpegHome(), func(pct int) {
			m.mu.Lock()
			m.ffget.Pct = pct
			m.mu.Unlock()
		})
		m.mu.Lock()
		m.ffget = FFmpegGet{}
		if err != nil {
			m.ffget.Err = err.Error()
			applog.Printf("clips: ffmpeg download failed: %v", err)
		} else {
			applog.Printf("clips: ffmpeg is in")
		}
		m.mu.Unlock()
		m.apply() // the buffer can start now
	}()
}

// fetchFFmpeg downloads the zip into dir, checks it, and keeps ffmpeg.exe
// (and the license) from it.
func fetchFFmpeg(url, dir string, progress func(pct int)) error {
	if dir == "" {
		return errors.New("no folder for it")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	zipPath := filepath.Join(dir, "ffmpeg-download.zip")
	defer os.Remove(zipPath)
	if err := download(url, zipPath, ffmpegZipSize, ffmpegSHA256, progress); err != nil {
		return err
	}
	return unpackFFmpeg(zipPath, dir)
}

// download saves url to path; it must be exactly size bytes with that sha256.
func download(url, path string, size int64, sum string, progress func(pct int)) error {
	client := &http.Client{Timeout: 20 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return errors.New("couldn't reach the download, check your internet")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the download said %d", resp.StatusCode)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	var got int64
	buf := make([]byte, 256<<10)
	last := -1
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			got += int64(n)
			if got > size {
				f.Close()
				return errors.New("the download isn't the file it should be")
			}
			h.Write(buf[:n])
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
			if pct := int(got * 100 / size); pct != last {
				last = pct
				progress(pct)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return errors.New("the download stopped, try again")
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if got != size || hex.EncodeToString(h.Sum(nil)) != sum {
		return errors.New("the download isn't the file it should be")
	}
	return nil
}

// unpackFFmpeg takes bin/ffmpeg.exe and LICENSE out of the zip.
func unpackFFmpeg(zipPath, dir string) error {
	z, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer z.Close()
	name := "ffmpeg" + exeSuffix
	var exe, lic *zip.File
	for _, f := range z.File {
		switch {
		case strings.HasSuffix(f.Name, "/bin/"+name):
			exe = f
		case strings.HasSuffix(f.Name, "/LICENSE"):
			lic = f
		}
	}
	if exe == nil {
		return errors.New("ffmpeg wasn't in the download")
	}
	if err := unzipTo(exe, filepath.Join(dir, name)); err != nil {
		return err
	}
	if lic != nil {
		_ = unzipTo(lic, filepath.Join(dir, "LICENSE.txt"))
	}
	return nil
}

// unzipTo writes one file from the zip, whole or not at all.
func unzipTo(f *zip.File, dst string) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	tmp := dst + ".part"
	w, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, io.LimitReader(r, 300<<20)); err != nil {
		w.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := w.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Remove(dst)
	return os.Rename(tmp, dst)
}
