package cli

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/yuseferi/token-defrag/internal/integrations"
)

//go:embed native/register.js
var nativeSource string

// writeNativePlugin writes only to a new private directory, never to the
// user's Claude installation. Use a stable absolute executable for Desktop.
func writeNativePlugin(dir string, live, sessionOnly bool) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(integrations.StableBinary(binary))
	if err != nil {
		return err
	}
	js := strings.NewReplacer("__TD_BINARY__", string(encoded), "__TD_LIVE__", fmt.Sprint(live), "__TD_SESSION_ONLY__", fmt.Sprint(sessionOnly)).Replace(nativeSource)
	for path, data := range map[string]string{
		".claude-plugin/plugin.json": `{"name":"tokendefrag-native","version":"0.2.0","license":"MIT","author":{"name":"TokenDefrag"},"description":"Local request optimization with Bash-only fallback for Claude Code"}`,
		"README.md": `TokenDefrag native request optimization for Claude Code.

This experimental mod processes Messages API bodies with the local TokenDefrag binary.
Claude sends each request itself. Live mode can replace older turns and tool results,
and stores originals locally for recovery. Where the host does not expose requests,
the plugin can shorten eligible Bash results only. Remove the standalone Bash hook first.
Use tokendefrag off to pause or disable this plugin in Claude Code.

After adding the generated local marketplace: /plugin install tokendefrag-native@tokendefrag-local`,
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

// Export a local marketplace for Claude Desktop. Claude handles user approval,
// enabling and removal. Do not mutate its settings or install anything here.
func exportNative(args []string, out io.Writer) error {
	live := len(args) == 2 && args[0] == "--live"
	if live {
		args = args[1:]
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("usage: tokendefrag claude export-native [--live] NEW_DIRECTORY")
	}
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err := writeNativePlugin(filepath.Join(dir, "native"), live, false); err != nil {
		return err
	}
	manifest := `{"name":"tokendefrag-local","owner":{"name":"TokenDefrag"},"metadata":{"description":"Local experimental Claude Code integrations"},"plugins":[{"name":"tokendefrag-native","source":"./native","description":"Experimental Claude Code native request optimization"}]}`
	meta := filepath.Join(dir, ".claude-plugin")
	if err := os.Mkdir(meta, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(meta, "marketplace.json"), []byte(manifest), 0600); err != nil {
		return err
	}
	fmt.Fprintf(out, "Created local marketplace (live: %t). Remove the standalone Bash hook before enabling. In Claude Code:\n/plugin marketplace add %s\n/plugin install tokendefrag-native@tokendefrag-local\n", live, dir)
	return nil
}
