package logtail

import (
	"testing"
	"time"
)

func TestUnrealStamp(t *testing.T) {
	got := UnrealStamp("[2026.12.15-23.08.21:123][ 42]LogTemp: hi")
	if want := time.Date(2026, 12, 15, 23, 8, 21, 123*int(time.Millisecond), time.UTC); !got.Equal(want) {
		t.Fatalf("got %v", got)
	}
	if !UnrealStamp("LogTemp: no time").IsZero() {
		t.Fatal("a line without a time got one")
	}
}
