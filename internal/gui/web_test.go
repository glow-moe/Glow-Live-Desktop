package gui

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The window is a web page inside, and that must never show: a browser's own
// pop-up has "127.0.0.1 says" on top. ask() and toast() are the app's.
func TestNoBrowserPopups(t *testing.T) {
	b, err := os.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	popup := regexp.MustCompile(`(^|[^\w.])(window\.)?(confirm|alert|prompt)\(`)
	for n, line := range strings.Split(string(b), "\n") {
		if popup.MatchString(line) && !strings.HasPrefix(strings.TrimSpace(line), "//") {
			t.Errorf("index.html:%d uses a browser pop-up, use ask() or toast(): %s", n+1, strings.TrimSpace(line))
		}
	}
	if !strings.Contains(string(b), `addEventListener("contextmenu", (e) => e.preventDefault())`) {
		t.Error("the browser's right-click menu is back")
	}
}
