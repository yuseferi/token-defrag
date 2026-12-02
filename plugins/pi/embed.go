// Package piplugin embeds the Pi extension for session-local loading.
package piplugin

import _ "embed"

// Source is the extension's TypeScript entry point.
//
//go:embed index.ts
var Source string
