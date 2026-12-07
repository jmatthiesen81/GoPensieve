package store

import (
	"testing"
	"unicode"
)

// FuzzParseQuery: whatever users type, only plain word tokens reach the
// FTS5 query (docs/en/storage.md: no FTS syntax injection).
func FuzzParseQuery(f *testing.F) {
	for _, s := range []string{"zugriff -alt", `"a" OR b*`, "NEAR(a b)", "col:term", "^x", "a AND (b OR c)", "-", "Straße", "日本語 テスト"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		q := ParseQuery(in)
		if len(q.Include)+len(q.Exclude) > maxQueryTerms {
			t.Fatalf("too many tokens: %d", len(q.Include)+len(q.Exclude))
		}
		for _, tok := range append(q.Include, q.Exclude...) {
			if len([]rune(tok)) < 2 {
				t.Fatalf("short token %q", tok)
			}
			for _, r := range tok {
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					t.Fatalf("token %q from %q contains %q", tok, in, r)
				}
			}
		}
	})
}
