package clips

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func testZip(t *testing.T) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range map[string]string{
		"ffmpeg-9.1-essentials_build/bin/ffmpeg" + exeSuffix: "the real thing",
		"ffmpeg-9.1-essentials_build/bin/ffplay" + exeSuffix: "not wanted",
		"ffmpeg-9.1-essentials_build/LICENSE":                "GPLv3",
	} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDownloadChecksSizeAndHash(t *testing.T) {
	body := testZip(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	sum := sha256.Sum256(body)
	good := hex.EncodeToString(sum[:])
	dir := t.TempDir()
	p := filepath.Join(dir, "f.zip")
	var pct int
	if err := download(srv.URL, p, int64(len(body)), good, func(n int) { pct = n }); err != nil || pct != 100 {
		t.Fatalf("good file: %v %d", err, pct)
	}
	if err := download(srv.URL, p, int64(len(body)), "00"+good[2:], func(int) {}); err == nil {
		t.Fatal("wrong hash kept")
	}
	if err := download(srv.URL, p, int64(len(body))-5, good, func(int) {}); err == nil {
		t.Fatal("bigger than it should be kept")
	}
	if err := download(srv.URL, p, int64(len(body))+5, good, func(int) {}); err == nil {
		t.Fatal("smaller than it should be kept")
	}
	if err := unpackFFmpeg(filepath.Join(dir, "missing.zip"), dir); err == nil {
		t.Fatal("no zip")
	}
	if err := download(srv.URL, p, int64(len(body)), good, func(int) {}); err != nil {
		t.Fatal(err)
	}
	if err := unpackFFmpeg(p, dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "ffmpeg"+exeSuffix)); string(b) != "the real thing" {
		t.Fatalf("ffmpeg %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "LICENSE.txt")); string(b) != "GPLv3" {
		t.Fatalf("license %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "ffplay"+exeSuffix)); err == nil {
		t.Fatal("took more than ffmpeg")
	}
}

// GLOW_FFMPEG_LIVE=1: the real download, checked and unpacked (manual).
func TestFetchFFmpegLive(t *testing.T) {
	if os.Getenv("GLOW_FFMPEG_LIVE") != "1" {
		t.Skip("manual")
	}
	dir := t.TempDir()
	if err := fetchFFmpeg(ffmpegURL, dir, func(int) {}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, "ffmpeg"+exeSuffix))
	if err != nil || st.Size() < 50<<20 {
		t.Fatalf("ffmpeg: %v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ffmpeg-download.zip")); err == nil {
		t.Fatal("the zip stayed")
	}
}
