package cli

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yuseferi/token-defrag/internal/integrations"
)

//go:embed native/register.js
var nativeSource string

// writeNativePlugin writes only to a new private directory, never to the
// user's Claude installation. The launcher removes it when the session ends.
func writeNativePlugin(dir string, live bool) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(integrations.StableBinary(binary))
	if err != nil {
		return err
	}
	js := strings.NewReplacer("__TD_BINARY__", string(encoded), "__TD_LIVE__", fmt.Sprint(live)).Replace(nativeSource)
	for path, data := range map[string]string{
		".claude-plugin/plugin.json": `{"name":"tokendefrag-native","version":"0.1.0","license":"MIT","author":{"name":"TokenDefrag"},"description":"Experimental local request optimization for Claude Code"}`,
		"README.md": `TokenDefrag native request optimization for Claude Code.

This experimental mod processes Messages API bodies with the local TokenDefrag binary.
Claude sends each request itself. Live mode can replace older turns and tool results,
and stores originals locally for recovery. Use tokendefrag off to pause it.
`,
		"hooks/hooks.json":  `{"modules":["./register.js"]}`,
		"hooks/register.js": js,
	} {
		target := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(data), 0600); err != nil {
			return err
		}
	}
	return nil
}
