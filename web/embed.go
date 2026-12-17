package webassets

import "embed"

// Files contains the page template and static assets served by the application.
//
//go:embed templates/index.html static assets/tarot
var Files embed.FS
