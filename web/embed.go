// Package web embeds the HTML templates and static assets into the binary, so
// the running container never loads anything from a CDN (docs/en/architecture.md).
package web

import "embed"

// Templates contains layout, partials and pages.
//
//go:embed templates
var Templates embed.FS

// Static contains CSS, JavaScript and images.
//
//go:embed static
var Static embed.FS
