package i18n

import (
	"regexp"
	"sort"
	"testing"
	"time"
)

var placeholder = regexp.MustCompile(`\{[a-z_]+\}`)

// TestCatalogsComplete fails if a language misses a key, has an extra key or
// uses different placeholders than the reference catalog (docs/en/web.md).
func TestCatalogsComplete(t *testing.T) {
	b, err := Load(Reference)
	if err != nil {
		t.Fatal(err)
	}
	ref := b.Keys(Reference)
	if len(b.Locales()) < 2 {
		t.Fatalf("expected at least en and de, got %v", b.Locales())
	}
	for _, code := range b.Locales() {
		cat := b.Keys(code)
		for k, v := range ref {
			tr, ok := cat[k]
			if !ok {
				t.Errorf("%s: missing key %q", code, k)
				continue
			}
			if tr == "" {
				t.Errorf("%s: empty translation for %q", code, k)
			}
			if !samePlaceholders(v, tr) {
				t.Errorf("%s: placeholders of %q differ: %q vs %q", code, k, v, tr)
			}
		}
		for k := range cat {
			if _, ok := ref[k]; !ok {
				t.Errorf("%s: key %q does not exist in the reference catalog", code, k)
			}
		}
	}
}

func samePlaceholders(a, b string) bool {
	pa, pb := placeholder.FindAllString(a, -1), placeholder.FindAllString(b, -1)
	sort.Strings(pa)
	sort.Strings(pb)
	if len(pa) != len(pb) {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return false
		}
	}
	return true
}

func TestNegotiate(t *testing.T) {
	b, _ := Load(Reference)
	cases := map[string]string{
		"de-DE,de;q=0.9,en;q=0.8": "de",
		"fr-FR,en;q=0.5":          "en",
		"en-US":                   "en",
		"fr":                      "",
		"de;q=0":                  "",
	}
	for header, want := range cases {
		got, _ := b.Negotiate(header)
		if got != want {
			t.Errorf("Negotiate(%q) = %q, want %q", header, got, want)
		}
	}
}

func TestFormatting(t *testing.T) {
	b, _ := Load(Reference)
	de, en := b.Localizer("de"), b.Localizer("en")
	if got := de.Number(1234567); got != "1.234.567" {
		t.Errorf("de number: %s", got)
	}
	if got := en.Bytes(1536 * 1024); got != "1.5 MiB" {
		t.Errorf("en bytes: %s", got)
	}
	if got := de.Bytes(1536 * 1024); got != "1,5 MiB" {
		t.Errorf("de bytes: %s", got)
	}
	if got := de.N("idea.documents", 1); got != "1 Dokument" {
		t.Errorf("de plural one: %s", got)
	}
	if got := en.N("idea.documents", 3); got != "3 documents" {
		t.Errorf("en plural other: %s", got)
	}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if got := de.Ago(now.Add(-3*time.Hour), now); got != "vor 3 Stunden" {
		t.Errorf("de ago: %s", got)
	}
	if got := de.T("search.placeholder", "workspace", "Team"); got != "In Team suchen …" {
		t.Errorf("interpolation: %s", got)
	}
	if got := b.Localizer("fr").Code(); got != "en" {
		t.Errorf("unknown locale must fall back to en, got %s", got)
	}
}
