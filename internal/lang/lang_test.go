package lang

import (
	"slices"
	"strings"
	"testing"
)

// Every language has the same texts with the same holes, and says something.
func TestTables(t *testing.T) {
	first := Table(Names[1].Code)
	for _, n := range Names[1:] {
		m := Table(n.Code)
		if len(m) == 0 {
			t.Fatalf("%s: no texts", n.Code)
		}
		for k := range first {
			if _, ok := m[k]; !ok {
				t.Errorf("%s: %q is missing", n.Code, k)
			}
		}
		for k, v := range m {
			if _, ok := first[k]; !ok {
				t.Errorf("%s: %q isn't in the others", n.Code, k)
			}
			a, b := hole.FindAllString(k, -1), hole.FindAllString(v, -1)
			// Holes fill in order, so the same ones in the same order.
			if !slices.Equal(a, b) {
				t.Errorf("%s: %q has other holes: %q", n.Code, k, v)
			}
			if strings.TrimSpace(v) == "" || strings.Contains(v, " - ") != strings.Contains(k, " - ") {
				t.Errorf("%s: %q reads wrong: %q", n.Code, k, v)
			}
		}
	}
}

func TestPick(t *testing.T) {
	for _, c := range []struct {
		setting string
		system  []string
		want    string
	}{
		{"", []string{"tr-TR", "en-US"}, "tr"},
		{"", []string{"es-419"}, "es"},
		{"", []string{"es_MX"}, "es"},
		{"", []string{"en-US", "tr-TR"}, "en"},
		{"", []string{"xx-XX", "tr-TR"}, "tr"},
		{"", nil, "en"},
		{"en", []string{"tr-TR"}, "en"},
		{"nope", []string{"tr-TR"}, "tr"},
		{"", []string{"de-DE", "tr-TR"}, "tr"},
		{"", []string{"pt-BR"}, "en"},
		{"pt-BR", []string{"tr-TR"}, "pt-BR"},
	} {
		if got := Pick(c.setting, c.system); got != c.want {
			t.Errorf("Pick(%q, %v) = %q, want %q", c.setting, c.system, got, c.want)
		}
	}
}

func TestT(t *testing.T) {
	defer Use("en")
	Use("tr")
	for in, want := range map[string]string{
		"Clip saved":                         "Klip kaydedildi",
		"The last 30 seconds, in your clips": "Son 30 saniye kliplerinde",
		"Watching · last push 3m ago":        "Bekliyor · son gönderim: 3 dk önce",
		"Triple Kill as Janna":               "Triple Kill as Janna",
		"Welcome to Bloxburg":                "Welcome to Bloxburg",
		"0:05 to 0:20":                       "0:05 ile 0:20 arası",
	} {
		if got := T(in); got != want {
			t.Errorf("T(%q) = %q, want %q", in, got, want)
		}
	}
	Use("en")
	if T("Clip saved") != "Clip saved" {
		t.Error("English isn't left alone")
	}
}
