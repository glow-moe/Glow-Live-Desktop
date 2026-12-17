// Package pair runs the browser authorize flow: start a pairing, open the link
// for the user to approve on glow.moe, and poll until the push token comes back.
package pair

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

var httpClient = &http.Client{Timeout: 8 * time.Second}

// BaseFrom derives the site base ("https://glow.moe") from the ingest endpoint.
func BaseFrom(endpoint string) string {
	if b := strings.TrimSuffix(endpoint, "/api/live/ingest"); b != endpoint && b != "" {
		return b
	}
	return "https://glow.moe"
}

type startResp struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
	URL    string `json:"url"`
	// Code is what the person types on the glow.moe page, proving the page is
	// the one this PC opened (not a link someone sent them).
	Code string `json:"code"`
}

// Version is sent with the start so glow.moe knows this build shows the code.
var Version = "dev"

type statusResp struct {
	Approved bool   `json:"approved"`
	Expired  bool   `json:"expired"`
	Token    string `json:"token"`
}

// Run performs the whole flow and returns the push token, or an error/timeout.
// onCode gets the code to show while the page waits for it (nil: not shown).
func Run(base string, onCode func(string)) (string, error) {
	return RunCtx(context.Background(), base, onCode)
}

// ErrCanceled: the person canceled the link while it waited for approval.
var ErrCanceled = errors.New("link canceled")

// RunCtx is Run that stops waiting when ctx ends (the app's Cancel).
func RunCtx(ctx context.Context, base string, onCode func(string)) (string, error) {
	sr, err := start(base)
	if err != nil {
		return "", err
	}
	if onCode != nil && sr.Code != "" {
		onCode(sr.Code)
	}
	fmt.Println("\nAuthorize this device in your browser:")
	fmt.Println("  " + sr.URL)
	if err := openBrowser(sr.URL); err != nil {
		fmt.Println("  (couldn't open the browser automatically - open the link above)")
	}
	fmt.Print("Waiting for approval")

	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ErrCanceled
		case <-time.After(2 * time.Second):
		}
		fmt.Print(".")
		st, err := poll(base, sr.ID, sr.Secret)
		if err != nil {
			continue
		}
		if st.Expired {
			return "", errors.New("pairing expired, start again")
		}
		if st.Approved && st.Token != "" {
			fmt.Println(" approved ✓")
			return st.Token, nil
		}
	}
	return "", errors.New("timed out waiting for approval")
}

func start(base string) (startResp, error) {
	var sr startResp
	req, err := http.NewRequest(http.MethodPost, base+"/api/live/pair/start", bytes.NewReader([]byte("{}")))
	if err != nil {
		return sr, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Glow-Live-Version", Version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return sr, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return sr, fmt.Errorf("start returned %s", resp.Status)
	}
	return sr, json.NewDecoder(resp.Body).Decode(&sr)
}

func poll(base, id, secret string) (statusResp, error) {
	var st statusResp
	u := fmt.Sprintf("%s/api/live/pair/status?id=%s&secret=%s", base, url.QueryEscape(id), url.QueryEscape(secret))
	resp, err := httpClient.Get(u)
	if err != nil {
		return st, err
	}
	defer resp.Body.Close()
	return st, json.NewDecoder(resp.Body).Decode(&st)
}

func openBrowser(u string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
	case "darwin":
		return exec.Command("open", u).Start()
	default:
		return exec.Command("xdg-open", u).Start()
	}
}
