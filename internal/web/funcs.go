package web

import (
	"html/template"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"

	"gopensieve/internal/view"
)

var funcs = template.FuncMap{
	"asset":   assetURL,
	"ideaURL": ideaURL,
	"docURL":  docURL,
	"rawURL": func(ws, id, p, commit string) string {
		u := "/w/" + ws + "/ideas/" + id + "/raw/" + escapePath(p)
		if commit != "" {
			u += "?at=" + url.QueryEscape(commit)
		}
		return u
	},
	"commitURL": func(ws, id, sha string) string { return "/w/" + ws + "/ideas/" + id + "/commits/" + sha },
	"qs":        qs,
	"initials":  initials,
	"add":       func(a, b int) int { return a + b },
	"hours":     func(d time.Duration) int { return int(d.Hours()) },
	"join":      strings.Join,
	"base":      path.Base,
	"dir": func(p string) string {
		if d := path.Dir(p); d != "." {
			return d + "/"
		}
		return ""
	},
	"lower":     strings.ToLower,
	"hasPrefix": strings.HasPrefix,
	"short": func(sha string) string {
		if len(sha) > 8 {
			return sha[:8]
		}
		return sha
	},
	"split": splitRows,
	"dict": func(kv ...any) map[string]any {
		m := make(map[string]any, len(kv)/2)
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
	"statusList": func() []view.Status { return view.AllStatuses },
	// roleOptions lists the roles an actor may assign (delegation rule).
	"roleOptions": func(actor string) []string {
		if actor == "owner" {
			return []string{"owner", "admin", "member", "viewer"}
		}
		return []string{"member", "viewer"}
	},
	"safeSnippet": func(s string) template.HTML {
		// Snippets are produced by the source with every part HTML-escaped and
		// only <mark> added.
		return template.HTML(s)
	},
	"count": func(m map[view.Status]int, st view.Status) int { return m[st] },
	"maxCount": func(m map[view.Status]int) int {
		mx := 1
		for _, v := range m {
			mx = max(mx, v)
		}
		return mx
	},
}

func ideaURL(ws, id string) string { return "/w/" + ws + "/ideas/" + id + "/" }

func docURL(ws, id, p, commit string) string {
	u := "/w/" + ws + "/ideas/" + id + "/doc/" + escapePath(p)
	if commit != "" {
		u += "?at=" + url.QueryEscape(commit)
	}
	return u
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// qs builds base?k=v&… and skips empty values.
func qs(base string, kv ...string) string {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			v.Set(kv[i], kv[i+1])
		}
	}
	if len(v) == 0 {
		return base
	}
	return base + "?" + v.Encode()
}

func initials(name string) string {
	var out []rune
	for _, f := range strings.Fields(name) {
		r := []rune(f)
		if len(r) > 0 && unicode.IsLetter(r[0]) {
			out = append(out, unicode.ToUpper(r[0]))
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "?"
	}
	return string(out)
}

// splitRow is one row of the side-by-side diff.
type splitRow struct {
	Left, Right *view.DiffLine
}

// splitRows pairs deleted and added lines of a hunk for the side-by-side view.
func splitRows(h view.Hunk) []splitRow {
	var rows []splitRow
	lines := h.Lines
	for i := 0; i < len(lines); {
		if lines[i].Kind == "context" {
			l := lines[i]
			rows = append(rows, splitRow{Left: &l, Right: &l})
			i++
			continue
		}
		var dels, adds []view.DiffLine
		for i < len(lines) && lines[i].Kind == "del" {
			dels = append(dels, lines[i])
			i++
		}
		for i < len(lines) && lines[i].Kind == "add" {
			adds = append(adds, lines[i])
			i++
		}
		for j := 0; j < max(len(dels), len(adds)); j++ {
			var row splitRow
			if j < len(dels) {
				row.Left = &dels[j]
			}
			if j < len(adds) {
				row.Right = &adds[j]
			}
			rows = append(rows, row)
		}
	}
	return rows
}
