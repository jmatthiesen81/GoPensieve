package markdown

import (
	"strings"
	"testing"
)

func resolver(p, frag string) string {
	if frag != "" {
		return "/doc/" + p + "#" + frag
	}
	return "/doc/" + p
}

func TestRenderSanitizesHTMLAndScripts(t *testing.T) {
	r := New()
	src := "# Title\n\n<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\n[click](javascript:alert(1))\n"
	res, err := r.Render(src, "README.md", resolver)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"<script", "onerror", "javascript:"} {
		if strings.Contains(res.HTML, bad) {
			t.Errorf("output contains %q: %s", bad, res.HTML)
		}
	}
}

func TestRenderBlocksImages(t *testing.T) {
	res, err := New().Render("![diagram](https://evil.example/track.png)\n", "README.md", resolver)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.HTML, "<img") {
		t.Fatalf("images must not be loaded: %s", res.HTML)
	}
	if !strings.Contains(res.HTML, "diagram") {
		t.Fatalf("alt text missing: %s", res.HTML)
	}
}

func TestRenderResolvesRelativeLinksAndTOC(t *testing.T) {
	src := "# Intro\n\nSee [the decision](../decisions/0001-storage.md#context).\n\n## Details\n"
	res, err := New().Render(src, "docs/overview.md", resolver)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.HTML, `href="/doc/decisions/0001-storage.md#context"`) {
		t.Errorf("relative link not resolved: %s", res.HTML)
	}
	if len(res.TOC) != 2 || res.TOC[1].Text != "Details" || res.TOC[1].ID == "" {
		t.Errorf("unexpected TOC: %+v", res.TOC)
	}
}

func TestFrontmatter(t *testing.T) {
	src := "---\nid: D-0001\nstatus: accepted\nsources:\n  - a\n  - b\n---\n# Body\n"
	res, err := New().Render(src, "decisions/0001.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Frontmatter) != 3 || res.Frontmatter[2].Value != "a, b" {
		t.Errorf("unexpected frontmatter: %+v", res.Frontmatter)
	}
	if strings.Contains(res.HTML, "D-0001") {
		t.Errorf("frontmatter rendered as body: %s", res.HTML)
	}
}
