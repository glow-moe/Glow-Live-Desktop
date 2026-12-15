// Package gsi is Valve's game state integration on this PC, shared by CS2
// and Dota 2: the cfg in the game's folder that points the game at the app
// (with a token of ours), and the loopback receiver that keeps the newest
// frame. Each game says which blocks of a frame go on (its Keep).
package gsi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// CfgName is the cfg file the game reads from its gamestate folder.
const CfgName = "gamestate_integration_glow.cfg"

// TokenRE finds the token in a cfg.
var TokenRE = regexp.MustCompile(`"token"\s+"([a-f0-9]{32})"`)

// WriteCfg writes (or refreshes) the cfg at path and returns the token the
// game will send: the one already in the file, else a new one. text makes
// the cfg for a token.
func WriteCfg(path string, text func(token string) string) (string, error) {
	token := ""
	if b, err := os.ReadFile(path); err == nil {
		if m := TokenRE.FindSubmatch(b); m != nil {
			token = string(m[1])
		}
	}
	if token == "" {
		buf := make([]byte, 16)
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		token = hex.EncodeToString(buf)
	}
	want := text(token)
	if b, err := os.ReadFile(path); err == nil && string(b) == want {
		return token, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
		return "", err
	}
	return token, nil
}

// Keep turns a frame (its blocks, token checked) into what is kept and sent
// on to glow.moe.
type Keep func(in map[string]json.RawMessage) (json.RawMessage, error)

// Receiver holds the newest frame the game sent.
type Receiver struct {
	token string
	keep  Keep
	mu    sync.Mutex
	frame json.RawMessage
	at    time.Time
}

// New is a receiver for frames carrying token, not listening (Listen does).
func New(token string, keep Keep) *Receiver { return &Receiver{token: token, keep: keep} }

// Listen starts the loopback receiver at addr for frames carrying token.
func Listen(addr, token string, keep Keep) (*Receiver, error) {
	if token == "" {
		return nil, errors.New("no token")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	r := New(token, keep)
	srv := &http.Server{Handler: r, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return r, nil
}

func (r *Receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	b, err := io.ReadAll(io.LimitReader(req.Body, 1<<20+1))
	if err != nil || len(b) > 1<<20 {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	frame, err := r.Accept(b)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	r.mu.Lock()
	r.frame, r.at = frame, time.Now()
	r.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

// Accept checks a frame's token and keeps what the game's Keep says.
func (r *Receiver) Accept(b []byte) (json.RawMessage, error) {
	var in map[string]json.RawMessage
	if json.Unmarshal(b, &in) != nil {
		return nil, errors.New("not json")
	}
	var auth struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(in["auth"], &auth) != nil || auth.Token != r.token {
		return nil, errors.New("bad token")
	}
	return r.keep(in)
}

// Latest is the newest frame if it is younger than maxAge.
func (r *Receiver) Latest(maxAge time.Duration) (json.RawMessage, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frame == nil || time.Since(r.at) > maxAge {
		return nil, false
	}
	return r.frame, true
}
