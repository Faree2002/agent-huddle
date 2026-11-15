// Package web holds the embedded user interface (no build step).
package web

import "embed"

//go:embed index.html app.js style.css i18n/*.json
var Files embed.FS
