package domain

import (
	"strings"

	"golang.org/x/text/unicode/norm"
)

var folder = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "ẞ", "ss")

// Fold normalizes text for the search index and search queries, so that
// "Straße" and "Strasse" or "Zugänge" and "Zugaenge" match (docs/en/storage.md, AC-30).
// The same function must be applied to indexed text and to queries.
func Fold(s string) string {
	return folder.Replace(strings.ToLower(norm.NFC.String(s)))
}
