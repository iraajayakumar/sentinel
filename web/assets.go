package web

import "embed"

// Static contains the self-hosted offline dashboard.
//go:embed index.html
var Static embed.FS
