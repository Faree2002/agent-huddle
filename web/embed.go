// Package web holds the embedded user interface (no build step).
package web

import "embed"

//go:embed index.html app.js dismiss.js style.css i18n/*.json icon.svg icon-alert.svg icon-192.png icon-512.png apple-touch-icon.png manifest.webmanifest
var Files embed.FS
