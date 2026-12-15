package clips

import (
	"runtime"
	"strings"
	"testing"
)

func TestHeartbeatLine(t *testing.T) {
	m := New()
	if got := m.heartbeatLine(); got != "" {
		t.Fatalf("not recording, got %q", got)
	}
	m.rec, m.game = fakeRec{}, "league"
	got := m.heartbeatLine()
	if !strings.HasPrefix(got, "clips: alive in league, go heap ") || !strings.Contains(got, "goroutines") {
		t.Fatalf("line %q", got)
	}
	if runtime.GOOS == "windows" && (!strings.Contains(got, ", app ") || !strings.Contains(got, "PC free")) {
		t.Fatalf("no app memory or free RAM on Windows: %q", got)
	}
	t.Log(got)
}
