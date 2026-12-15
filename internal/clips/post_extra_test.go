package clips

import (
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestTitleFor(t *testing.T) {
	if got := (Cut{Title: "  clutch \n 1v4\t on Mirage "}).titleFor(clipMeta{Title: "ACE on Mirage"}); got != "clutch 1v4 on Mirage" {
		t.Fatalf("own title %q", got)
	}
	if got := (Cut{}).titleFor(clipMeta{Title: "PENTA KILL"}); got != "PENTA KILL" {
		t.Fatalf("app title %q", got)
	}
	if got := (Cut{}).titleFor(clipMeta{Title: "Clip"}); got != "" {
		t.Fatalf("no title %q", got)
	}
	long := ""
	for i := 0; i < 80; i++ {
		long += "a"
	}
	if got := cleanTitle(long); len([]rune(got)) != 60 {
		t.Fatalf("long title %d", len(got))
	}
}

func TestOfflinePostWaitsForTheMember(t *testing.T) {
	m := New()
	m.posting = map[string]*PostState{}
	var online atomic.Bool
	var calls atomic.Int32
	call := func(method string, body any, out any) (int, error) {
		calls.Add(1)
		if !online.Load() {
			return 0, errors.New("no network")
		}
		return http.StatusOK, nil
	}
	got := make(chan []string, 1)
	m.OnBackOnline(func(titles []string) { got <- titles })
	cut := &Cut{From: 2, To: 9, Title: "mine"}
	m.endPost(t.TempDir(), "c1", clipMeta{Title: "ACE"}, Posted{}, offlineErr{"glow.moe can't be reached right now"}, cut, call)
	m.mu.Lock()
	st := *m.posting["c1"]
	m.mu.Unlock()
	if !st.Offline || st.Cut == nil || st.Cut.Title != "mine" {
		t.Fatalf("state %+v", st)
	}
	// An auto-post that fails offline isn't watched.
	m.endPost(t.TempDir(), "c2", clipMeta{}, Posted{}, offlineErr{"x"}, nil, call)
	m.mu.Lock()
	if m.posting["c2"].Offline {
		t.Fatal("auto post marked offline")
	}
	m.mu.Unlock()
	online.Store(true)
	select {
	case titles := <-got:
		if len(titles) != 1 {
			t.Fatalf("titles %v", titles)
		}
	case <-time.After(onlineEvery + 5*time.Second):
		t.Fatal("never told it's back")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.posting["c1"].Stage != "error" {
		t.Fatal("it posted on its own")
	}
}
