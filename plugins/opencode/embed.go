// Package opencodeplugin embeds the OpenCode plugin so the CLI can install it.
package opencodeplugin

import _ "embed"

// Source is the plugin's TypeScript entry point.
//
//go:embed index.ts
var Source string
