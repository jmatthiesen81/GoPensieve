// Package markdown renders repository documents to safe HTML
// (docs/en/web.md): raw HTML is disabled, the output is sanitized again, external
// images are never loaded and relative links are resolved to document URLs.
package markdown

import (
	"bytes"
	"fmt"
	"net/url"
	"path"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"gopkg.in/yaml.v3"

	"gopensieve/internal/view"
)

// Field is one frontmatter entry, in document order.
type Field struct {
	Key   string
	Value string
}

// Result of rendering a document.
type Result struct {
	HTML        string
	TOC         []view.Heading
	Frontmatter []Field
}

// LinkResolver maps a repository-relative path (already cleaned, without
// leading slash) to a URL. It is used for relative links between documents.
type LinkResolver func(repoPath, fragment string) string

// Renderer converts Markdown to sanitized HTML.
type Renderer struct {
	md     goldmark.Markdown
	policy *bluemonday.Policy
}

// New creates a renderer.
func New() *Renderer {
	md := goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	)
	p := bluemonday.UGCPolicy()
	p.AllowAttrs("id").Matching(bluemonday.SpaceSeparatedTokens).OnElements("h1", "h2", "h3", "h4", "h5", "h6")
	p.AllowAttrs("class").Matching(bluemonday.SpaceSeparatedTokens).OnElements("code", "span", "a")
	p.AllowAttrs("type", "checked", "disabled").OnElements("input")
	p.RequireNoReferrerOnLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)
	return &Renderer{md: md, policy: p}
}

// SplitFrontmatter separates a leading YAML frontmatter block from the body.
func SplitFrontmatter(src string) (front, body string) {
	if !strings.HasPrefix(src, "---\n") {
		return "", src
	}
	rest := src[4:]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		if strings.HasSuffix(rest, "\n---") {
			return rest[:len(rest)-4], ""
		}
		return "", src
	}
	return rest[:end], rest[end+5:]
}

// Render converts src. docPath is the repository path of the document, used to
// resolve relative links; resolve may be nil to leave links unchanged.
func (r *Renderer) Render(src, docPath string, resolve LinkResolver) (Result, error) {
	var res Result
	front, body := SplitFrontmatter(src)
	if front != "" {
		res.Frontmatter = parseFront(front)
	}
	source := []byte(body)
	doc := r.md.Parser().Parse(text.NewReader(source))
	var images []*ast.Image

	err := ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.Heading:
			id, _ := node.AttributeString("id")
			idStr := ""
			if b, ok := id.([]byte); ok {
				idStr = string(b)
			}
			res.TOC = append(res.TOC, view.Heading{Level: node.Level, Text: plainText(node, source), ID: idStr})
		case *ast.Link:
			node.Destination = []byte(rewriteLink(string(node.Destination), docPath, resolve))
		case *ast.Image:
			images = append(images, node)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return res, err
	}
	// Never load images: replace each with a link showing the alt text. Done
	// after the walk because replacing nodes while walking breaks iteration.
	for _, img := range images {
		dest := string(img.Destination)
		alt := plainText(img, source)
		if alt == "" {
			alt = dest
		}
		link := ast.NewLink()
		link.Destination = []byte(rewriteLink(dest, docPath, resolve))
		link.SetAttributeString("class", []byte("md-image-link"))
		link.AppendChild(link, ast.NewString([]byte("🖼 "+alt)))
		img.Parent().ReplaceChild(img.Parent(), img, link)
	}
	var buf bytes.Buffer
	if err := r.md.Renderer().Render(&buf, source, doc); err != nil {
		return res, err
	}
	res.HTML = r.policy.Sanitize(buf.String())
	return res, nil
}

func plainText(n ast.Node, source []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := c.(type) {
		case *ast.Text:
			b.Write(t.Segment.Value(source))
		case *ast.String:
			b.Write(t.Value)
		case *ast.CodeSpan:
			for ch := t.FirstChild(); ch != nil; ch = ch.NextSibling() {
				if tx, ok := ch.(*ast.Text); ok {
					b.Write(tx.Segment.Value(source))
				}
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

func rewriteLink(dest, docPath string, resolve LinkResolver) string {
	u, err := url.Parse(dest)
	if err != nil {
		return "#"
	}
	if u.Scheme != "" || u.Host != "" {
		if u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "mailto" {
			return dest
		}
		return "#" // javascript:, data: and friends
	}
	if resolve == nil || u.Path == "" {
		return dest // pure fragment or no resolver
	}
	target := u.Path
	if !strings.HasPrefix(target, "/") {
		target = path.Join(path.Dir(docPath), target)
	}
	target = strings.TrimPrefix(path.Clean("/"+target), "/")
	return resolve(target, u.Fragment)
}

func parseFront(src string) []Field {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(src), &node); err != nil || len(node.Content) == 0 {
		return []Field{{Key: "frontmatter", Value: src}}
	}
	m := node.Content[0]
	if m.Kind != yaml.MappingNode {
		return nil
	}
	var out []Field
	for i := 0; i+1 < len(m.Content); i += 2 {
		out = append(out, Field{Key: m.Content[i].Value, Value: nodeString(m.Content[i+1])})
	}
	return out
}

func nodeString(n *yaml.Node) string {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag == "!!null" {
			return "–"
		}
		return n.Value
	case yaml.SequenceNode:
		parts := make([]string, 0, len(n.Content))
		for _, c := range n.Content {
			parts = append(parts, nodeString(c))
		}
		return strings.Join(parts, ", ")
	case yaml.MappingNode:
		parts := make([]string, 0, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			parts = append(parts, fmt.Sprintf("%s: %s", n.Content[i].Value, nodeString(n.Content[i+1])))
		}
		return strings.Join(parts, "; ")
	}
	return ""
}
