package web

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"strings"

	assets "gopensieve/web"
)

// assetVersions maps static paths to a short content hash. URLs carry the
// hash (?v=…), so browsers fetch new styles right after an update while the
// files themselves can be cached for a long time.
var assetVersions = func() map[string]string {
	out := map[string]string{}
	_ = fs.WalkDir(assets.Static, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, err := fs.ReadFile(assets.Static, p)
		if err != nil {
			return nil
		}
		sum := sha256.Sum256(b)
		out[strings.TrimPrefix(p, "static/")] = hex.EncodeToString(sum[:])[:10]
		return nil
	})
	return out
}()

// assetURL returns the versioned URL of a static file.
func assetURL(p string) string {
	if v, ok := assetVersions[p]; ok {
		return "/static/" + p + "?v=" + v
	}
	return "/static/" + p
}
