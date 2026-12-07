package store

import (
	"html"
	"strings"

	"gopensieve/internal/domain"
)

// Snippet returns the first line of body that contains a token, HTML-escaped,
// with every match wrapped in <mark>. Tokens are folded (domain.Fold); the
// matching maps folded positions back to the original text, so "Straße" is
// highlighted for the query "strasse".
func Snippet(body string, tokens []string, maxRunes int) string {
	var fallback string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "#>-*| "))
		if line == "" || strings.HasPrefix(line, "```") {
			continue
		}
		if fallback == "" {
			fallback = line
		}
		if out, ok := highlightLine(line, tokens, maxRunes); ok {
			return out
		}
	}
	return html.EscapeString(truncateRunes(fallback, maxRunes))
}

func highlightLine(line string, tokens []string, maxRunes int) (string, bool) {
	runes := []rune(line)
	// folded text with a map from folded byte offset to original rune index
	var folded strings.Builder
	var origAt []int
	for i, r := range runes {
		f := domain.Fold(string(r))
		for range len(f) {
			origAt = append(origAt, i)
		}
		folded.WriteString(f)
	}
	fs := folded.String()
	marks := make([]bool, len(runes))
	found := false
	for _, t := range tokens {
		for start := 0; ; {
			i := strings.Index(fs[start:], t)
			if i < 0 {
				break
			}
			b, e := start+i, start+i+len(t)
			for k := origAt[b]; k <= origAt[e-1]; k++ {
				marks[k] = true
			}
			found = true
			start = e
		}
	}
	if !found {
		return "", false
	}
	// Center the window on the first match.
	first := 0
	for i, m := range marks {
		if m {
			first = i
			break
		}
	}
	from := max(0, first-maxRunes/3)
	to := min(len(runes), from+maxRunes)
	var b strings.Builder
	if from > 0 {
		b.WriteString("…")
	}
	in := false
	for i := from; i < to; i++ {
		if marks[i] && !in {
			b.WriteString("<mark>")
			in = true
		}
		if !marks[i] && in {
			b.WriteString("</mark>")
			in = false
		}
		b.WriteString(html.EscapeString(string(runes[i])))
	}
	if in {
		b.WriteString("</mark>")
	}
	if to < len(runes) {
		b.WriteString("…")
	}
	return b.String(), true
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
