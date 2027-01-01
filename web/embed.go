// Package web holds the embedded user interface (no build step).
package web

import "embed"

//go:embed index.html app.js demo.js dismiss.js live.js ronda.js text.js style.css mesa.svg fonts/*.woff2 i18n/*.json icon.svg icon-alert.svg icon-192.png icon-512.png apple-touch-icon.png manifest.webmanifest
var Files embed.FS
