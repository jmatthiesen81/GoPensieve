// Package i18n provides the UI translations (docs/en/web.md).
//
// Catalogs are flat JSON files per language in locales/, embedded into the
// binary. English is the reference catalog. Placeholders use {name}; plural
// forms use the suffixes .one and .other.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed locales/*.json
var localeFS embed.FS

// Reference is the catalog every other catalog is checked against.
const Reference = "en"

// Bundle holds all loaded catalogs.
type Bundle struct {
	catalogs map[string]map[string]string
	fallback string
	// OnMissing, if set, is called for every key without a translation in
	// the requested language. Used for logging and in tests.
	OnMissing func(locale, key string)
}

// Load reads all embedded catalogs.
func Load(fallback string) (*Bundle, error) {
	return loadFS(localeFS, "locales", fallback)
}

func loadFS(fsys fs.FS, dir, fallback string) (*Bundle, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	b := &Bundle{catalogs: map[string]map[string]string{}, fallback: fallback}
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".json" {
			continue
		}
		raw, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		cat := map[string]string{}
		if err := json.Unmarshal(raw, &cat); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		b.catalogs[strings.TrimSuffix(e.Name(), ".json")] = cat
	}
	if _, ok := b.catalogs[fallback]; !ok {
		return nil, fmt.Errorf("fallback locale %q has no catalog", fallback)
	}
	return b, nil
}

// Keys returns all keys of a catalog.
func (b *Bundle) Keys(code string) map[string]string { return b.catalogs[code] }

// Locales returns the available language codes, sorted.
func (b *Bundle) Locales() []string {
	out := make([]string, 0, len(b.catalogs))
	for code := range b.catalogs {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

// Has reports whether a catalog exists for code.
func (b *Bundle) Has(code string) bool {
	_, ok := b.catalogs[code]
	return ok
}

// Localizer returns a translator for code, falling back to the bundle default.
func (b *Bundle) Localizer(code string) *Localizer {
	if !b.Has(code) {
		code = b.fallback
	}
	return &Localizer{b: b, code: code}
}

// Negotiate picks the best supported locale from an Accept-Language header.
func (b *Bundle) Negotiate(acceptLanguage string) (string, bool) {
	type cand struct {
		code string
		q    float64
	}
	var cands []cand
	for _, part := range strings.Split(acceptLanguage, ",") {
		fields := strings.Split(strings.TrimSpace(part), ";")
		tag := strings.ToLower(strings.TrimSpace(fields[0]))
		if tag == "" {
			continue
		}
		q := 1.0
		for _, f := range fields[1:] {
			if v, ok := strings.CutPrefix(strings.TrimSpace(f), "q="); ok {
				if p, err := strconv.ParseFloat(v, 64); err == nil {
					q = p
				}
			}
		}
		base, _, _ := strings.Cut(tag, "-")
		cands = append(cands, cand{base, q})
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].q > cands[j].q })
	for _, c := range cands {
		if c.q > 0 && b.Has(c.code) {
			return c.code, true
		}
	}
	return "", false
}

// Localizer translates keys for one language.
type Localizer struct {
	b    *Bundle
	code string
}

// Code returns the language code, e.g. "de".
func (l *Localizer) Code() string { return l.code }

// T translates key. args are name/value pairs for {name} placeholders.
func (l *Localizer) T(key string, args ...any) string {
	return interpolate(l.lookup(key), args)
}

// N translates a plural key for count n; {count} is set automatically.
func (l *Localizer) N(key string, n int, args ...any) string {
	form := ".other"
	if n == 1 {
		form = ".one"
	}
	return interpolate(l.lookup(key+form), append([]any{"count", l.Number(n)}, args...))
}

func (l *Localizer) lookup(key string) string {
	if s, ok := l.b.catalogs[l.code][key]; ok {
		return s
	}
	if l.b.OnMissing != nil {
		l.b.OnMissing(l.code, key)
	}
	if s, ok := l.b.catalogs[l.b.fallback][key]; ok {
		return s
	}
	return key
}

func interpolate(s string, args []any) string {
	if len(args) < 2 || !strings.Contains(s, "{") {
		return s
	}
	pairs := make([]string, 0, len(args))
	for i := 0; i+1 < len(args); i += 2 {
		pairs = append(pairs, "{"+fmt.Sprint(args[i])+"}", fmt.Sprint(args[i+1]))
	}
	return strings.NewReplacer(pairs...).Replace(s)
}

// Number formats an integer with the language's thousands separator.
func (l *Localizer) Number(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	sep := l.T("format.thousands_sep")
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, sep...)
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

// Bytes formats a size in binary units, e.g. "1.5 MiB" / "1,5 MiB".
func (l *Localizer) Bytes(n int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	var s string
	if i == 0 || v >= 100 {
		s = strconv.FormatFloat(v, 'f', 0, 64)
	} else {
		s = strconv.FormatFloat(v, 'f', 1, 64)
	}
	return strings.Replace(s, ".", l.T("format.decimal_sep"), 1) + " " + units[i]
}

// Date formats a date in the language's style.
func (l *Localizer) Date(t time.Time) string { return t.Format(l.T("format.date")) }

// DateTime formats a timestamp in the language's style.
func (l *Localizer) DateTime(t time.Time) string { return t.Format(l.T("format.datetime")) }

// Ago formats the time elapsed since t relative to now, e.g. "3 hours ago".
func (l *Localizer) Ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return l.T("time.just_now")
	case d < time.Hour:
		return l.N("time.minutes_ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return l.N("time.hours_ago", int(d/time.Hour))
	case d < 30*24*time.Hour:
		return l.N("time.days_ago", int(d/(24*time.Hour)))
	default:
		return l.Date(t)
	}
}
