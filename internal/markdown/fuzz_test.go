package markdown

import (
	"regexp"
	"strings"
	"testing"
)

var dangerous = regexp.MustCompile(`(?i)<\s*(script|iframe|object|embed|style|form|input|svg|math|base|meta|link)\b|\son[a-z]+\s*=|javascript:|vbscript:|data:text/html`)

// FuzzRender: no Markdown input produces active content (docs/en/security.md: XSS
// through Markdown is never executed; AC-11).
func FuzzRender(f *testing.F) {
	for _, s := range []string{
		"# Title\n\n<script>alert(1)</script>",
		"[x](javascript:alert(1))", "[x](JaVaScRiPt:alert(1))", "![i](https://evil.example/x.png)",
		"<img src=x onerror=alert(1)>", "<a href=\"javascript:x\">a</a>", "[x](data:text/html;base64,PHNjcmlwdD4=)",
		"---\ntitle: <script>x</script>\n---\nbody", "| a | b |\n|---|---|\n| <b onclick=x> | c |", "```html\n<script>\n```",
		"<svg/onload=alert(1)>", "[x](vbscript:msgbox)", "<iframe src=x>", "[a]: javascript:alert(1)\n\n[a]",
	} {
		f.Add(s)
	}
	r := New()
	f.Fuzz(func(t *testing.T, src string) {
		res, err := r.Render(src, "doc.md", func(p, frag string) string { return "/doc/" + p })
		if err != nil {
			return
		}
		// Code blocks and text are escaped: the dangerous patterns may only
		// appear HTML-escaped (&lt;script), never as markup or attributes.
		if m := dangerous.FindString(res.HTML); m != "" && !escapedOnly(res.HTML, m) {
			t.Fatalf("active content %q in output for %q:\n%s", m, src, res.HTML)
		}
	})
}

// escapedOnly reports whether every occurrence of m sits inside text, i.e.
// the output contains no raw "<" tag start for it and no attribute.
func escapedOnly(html, m string) bool {
	lm := strings.ToLower(m)
	if strings.HasPrefix(lm, "<") {
		return false // a raw tag start
	}
	if strings.Contains(lm, "javascript:") || strings.Contains(lm, "vbscript:") || strings.Contains(lm, "data:text/html") {
		// Allowed as escaped text, not inside href/src attributes.
		return !regexp.MustCompile(`(?i)(href|src)\s*=\s*"[^"]*` + regexp.QuoteMeta(lm)).MatchString(strings.ToLower(html))
	}
	// on...= inside text is harmless only if it is not within a tag.
	return !regexp.MustCompile(`(?i)<[^>]*` + regexp.QuoteMeta(lm)).MatchString(html)
}
