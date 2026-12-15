package gsi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cfg(token string) string { return `"auth" { "token" "` + token + `" }` }

func TestWriteCfgKeepsItsToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gamestate_integration", CfgName)
	tok, err := WriteCfg(path, cfg)
	if err != nil || len(tok) != 32 {
		t.Fatalf("token %q err %v", tok, err)
	}
	again, err := WriteCfg(path, cfg)
	if err != nil || again != tok {
		t.Fatalf("second write changed the token: %q -> %q (%v)", tok, again, err)
	}
	if b, _ := os.ReadFile(path); string(b) != cfg(tok) {
		t.Fatalf("cfg %q", b)
	}
}

func TestReceiverChecksTheToken(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef"
	keep := func(in map[string]json.RawMessage) (json.RawMessage, error) { return in["map"], nil }
	r := New(tok, keep)
	post := func(body string) int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		return w.Code
	}
	if code := post(`{"auth":{"token":"ffffffffffffffffffffffffffffffff"},"map":{"name":"x"}}`); code != http.StatusForbidden {
		t.Fatalf("wrong token got %d", code)
	}
	if _, ok := r.Latest(time.Minute); ok {
		t.Fatal("kept a frame with the wrong token")
	}
	if code := post(`{"auth":{"token":"` + tok + `"},"map":{"name":"de_dust2"}}`); code != http.StatusOK {
		t.Fatalf("right token got %d", code)
	}
	if f, ok := r.Latest(time.Minute); !ok || string(f) != `{"name":"de_dust2"}` {
		t.Fatalf("frame %s %v", f, ok)
	}
	time.Sleep(20 * time.Millisecond)
	if _, ok := r.Latest(time.Millisecond); ok {
		t.Fatal("an old frame came back")
	}
	var nilR *Receiver
	if _, ok := nilR.Latest(time.Minute); ok {
		t.Fatal("nil receiver had a frame")
	}
}
