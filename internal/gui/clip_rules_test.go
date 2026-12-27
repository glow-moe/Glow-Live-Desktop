package gui

import (
	"testing"

	"github.com/glow-moe/glow-collector/internal/config"
)

// Nothing goes up on its own before the member's yes to the clip rules;
// clips on this PC keep saving.
func TestClipRulesHoldAutoPost(t *testing.T) {
	c := config.Config{ClipsOn: true, ClipsConsent: true, ClipsAutoPost: true}
	if s := clipSettings(c); s.AutoPost || !s.On {
		t.Fatalf("before the yes: %+v", s)
	}
	c.ClipsRulesAt = 1798000000000
	if s := clipSettings(c); !s.AutoPost {
		t.Fatal("after the yes: auto-post is off")
	}
}

func TestWithRules(t *testing.T) {
	start := map[string]any{"action": "start"}
	withRules(start, 5)
	if start["rulesAt"] != int64(5) {
		t.Fatalf("start: %v", start)
	}
	for _, m := range []map[string]any{{"action": "done"}, {"action": "start"}} {
		at := int64(5)
		if m["action"] == "start" {
			at = 0 // not agreed yet
		}
		if withRules(m, at); m["rulesAt"] != nil {
			t.Fatalf("%v", m)
		}
	}
	withRules(nil, 5)
}
