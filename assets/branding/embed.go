// Package branding exposes the Agent Huddle icon to the program (tray icon on Windows).
package branding

import _ "embed"

// ICO is the multi-size Windows icon (four colored circles in a ring).
//
//go:embed agent-huddle.ico
var ICO []byte
