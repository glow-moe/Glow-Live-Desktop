// Package lang is the app's words in the member's language. English is what
// the code says; <code>.json maps those exact words to the translation, so a
// text nobody translated yet simply stays English. The window does the same
// with web/i18n.js and the same tables.
//
// A new language is one more json with the same keys, plus its line in Names.
// {n} stands for a number, {t} for a time (0:12) and {s} for anything else, in
// both.
package lang

import (
	"embed"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"sync"
)

//go:embed *.json
var files embed.FS

// Name is a language as the picker shows it.
type Name struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	// Machine: translated by a machine, so it's only there to pick and never
	// opens by itself (glow.moe does the same).
	Machine bool `json:"machine,omitempty"`
}

// Names are the languages the app speaks, as glow.moe names them.
var Names = []Name{
	{"en", "English", false}, {"tr", "Türkçe", false}, {"es", "Español (LatAm)", false},
	{"ja", "日本語", true}, {"pt-BR", "Português (BR)", true}, {"de", "Deutsch", true},
	{"fr", "Français", true}, {"id", "Bahasa Indonesia", true}, {"ko", "한국어", true},
	{"vi", "Tiếng Việt", true}, {"th", "ไทย", true}, {"it", "Italiano", true},
	{"nl", "Nederlands", true}, {"zh-TW", "繁體中文", true}, {"pl", "Polski", true},
	{"he", "עברית", true}, {"ar", "العربية", true}, {"uk", "Українська", true},
	{"ru", "Русский", true},
}

func known(code string) bool {
	for _, n := range Names {
		if n.Code == code {
			return true
		}
	}
	return false
}

// Pick is the language for a setting ("" is the PC's own) and the PC's
// languages in the order Windows has them: the first one a person translated
// ("es-AR" is "es"), else English.
func Pick(setting string, system []string) string {
	if known(setting) {
		return setting
	}
	for _, tag := range system {
		base, _, _ := strings.Cut(strings.ToLower(strings.ReplaceAll(tag, "_", "-")), "-")
		for _, n := range Names {
			if n.Code == base && !n.Machine {
				return base
			}
		}
	}
	return "en"
}

type pattern struct {
	re  *regexp.Regexp
	key string
	out string
}

var (
	mu       sync.RWMutex
	code     = "en"
	table    map[string]string
	patterns []pattern
)

// Table is one language's words ("" and "en": none).
func Table(c string) map[string]string {
	b, err := files.ReadFile(c + ".json")
	if err != nil {
		return nil
	}
	var m map[string]string
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

var hole = regexp.MustCompile(`\{[nst]\}`)

// Use switches the language the app speaks from here on.
func Use(c string) {
	m := Table(c)
	var ps []pattern
	for k, v := range m {
		if !hole.MatchString(k) {
			continue
		}
		re := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(regexp.QuoteMeta(k), `\{n\}`, `(\d+)`), `\{t\}`, `([\d:.]+)`), `\{s\}`, `(.+?)`)
		ps = append(ps, pattern{regexp.MustCompile("^" + re + "$"), k, v})
	}
	// The one that says most first: "LIVE - {s}" before "{s}"-heavy ones.
	sort.Slice(ps, func(i, j int) bool {
		a, b := len(hole.ReplaceAllString(ps[i].key, "")), len(hole.ReplaceAllString(ps[j].key, ""))
		return a > b || (a == b && ps[i].key < ps[j].key)
	})
	mu.Lock()
	defer mu.Unlock()
	code, table, patterns = c, m, ps
	if m == nil {
		code = "en"
	}
}

// Code is the language in use.
func Code() string {
	mu.RLock()
	defer mu.RUnlock()
	return code
}

// T is s in the language in use. A line of parts ("Recording · Fortnite") is
// translated part by part; what isn't known stays as it is.
func T(s string) string {
	mu.RLock()
	defer mu.RUnlock()
	if table == nil || s == "" {
		return s
	}
	if v, ok := one(s); ok {
		return v
	}
	parts := strings.Split(s, " · ")
	if len(parts) == 1 {
		return s
	}
	for i, p := range parts {
		if v, ok := one(p); ok {
			parts[i] = v
		}
	}
	return strings.Join(parts, " · ")
}

// inner is what a hole holds: "last push {s}" may hold "3m ago".
func inner(s string) string {
	if v, ok := table[s]; ok {
		return v
	}
	if strings.HasSuffix(s, " ago") {
		v, _ := one(s)
		return v
	}
	return s
}

func one(s string) (string, bool) {
	if v, ok := table[s]; ok {
		return v, true
	}
	for _, p := range patterns {
		m := p.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		i := 0
		return hole.ReplaceAllStringFunc(p.out, func(string) string { i++; return inner(m[i]) }), true
	}
	return s, false
}
