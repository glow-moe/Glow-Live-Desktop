package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateSig(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	key := base64.StdEncoding.EncodeToString(pub)
	sha := hex.EncodeToString(make([]byte, 32))
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, signedText("v27.2", "glow-live-macos", sha)))
	if err := checkUpdateSig(key, "v27.2", "glow-live-macos", sha, sig); err != nil {
		t.Fatal("our own signature was refused:", err)
	}
	for name, err := range map[string]error{
		"another tag":  checkUpdateSig(key, "v27.3", "glow-live-macos", sha, sig),
		"another file": checkUpdateSig(key, "v27.2", "glow-live-linux-x64", sha, sig),
		"another hash": checkUpdateSig(key, "v27.2", "glow-live-macos", "ff"+sha[2:], sig),
		"another key":  checkUpdateSig(updateKey, "v27.2", "glow-live-macos", sha, sig),
		"no signature": checkUpdateSig(key, "v27.2", "glow-live-macos", sha, ""),
	} {
		if !errors.Is(err, errNotOurs) {
			t.Errorf("%s got through: %v", name, err)
		}
	}
	if b, err := base64.StdEncoding.DecodeString(updateKey); err != nil || len(b) != ed25519.PublicKeySize {
		t.Error("updateKey isn't a public key")
	}
}

// A file with the right checksum that isn't signed by us never lands.
func TestForeignUpdateIsRefused(t *testing.T) {
	body := []byte("MZ not ours")
	sum := sha256.Sum256(body)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(body) }))
	defer srv.Close()
	hostedMu.Lock()
	was := hosted
	hosted = &hostedRelease{Tag: "v99.1", Files: map[string]hostedFile{assetName(): {URL: srv.URL, SHA256: hex.EncodeToString(sum[:])}}}
	hostedMu.Unlock()
	defer func() { hostedMu.Lock(); hosted = was; hostedMu.Unlock() }()

	dst := filepath.Join(t.TempDir(), "v99.1", "glow-live.exe")
	if err := Download("v99.1", dst); !errors.Is(err, errNotOurs) {
		t.Fatalf("Download = %v, want errNotOurs", err)
	}
	if err := Apply("v99.1"); !errors.Is(err, errNotOurs) {
		t.Fatalf("Apply = %v, want errNotOurs", err)
	}
	for _, f := range []string{dst, dst + ".new"} {
		if _, err := os.Stat(f); err == nil {
			t.Error("left behind:", f)
		}
	}
	verify = func(string, string, string) error { return nil }
	defer func() { verify = verifyOurs }()
	if err := Download("v99.1", dst); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); string(got) != string(body) {
		t.Error("the file that landed isn't the download")
	}
}
