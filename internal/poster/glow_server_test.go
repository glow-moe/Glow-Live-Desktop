package poster

import (
	"encoding/json"
	"testing"
	"time"
)

func TestOnGlowServer(t *testing.T) {
	now := time.Now()
	hearGlowServer(json.RawMessage(`{"appId":70,"map":"Crossfire","players":1,"max":16}`), now)
	if s := OnGlowServer(70, now); s == nil || s.Map != "Crossfire" {
		t.Fatalf("not heard: %+v", s)
	}
	if OnGlowServer(550, now) != nil {
		t.Fatal("another game")
	}
	hearGlowServer(nil, now) // an answer to another kind of frame
	if OnGlowServer(70, now) == nil {
		t.Fatal("dropped without word")
	}
	if OnGlowServer(70, now.Add(3*time.Minute)) != nil {
		t.Fatal("kept after the site went quiet")
	}
	hearGlowServer(json.RawMessage(`null`), now)
	if OnGlowServer(70, now) != nil {
		t.Fatal("left the server")
	}
}
