package integrations

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Installed entries end with this shell comment.
const hookMarker = " # tokendefrag:managed-bash-v1"

// Only remove the exact shell form that v0.12.0 and v0.13.0 installed. Preserve user-edited commands
// even when they still carry our marker.
var managedCommand = regexp.MustCompile(`^'/(?:[^'\r\n]|'\\'')*' claude-hook(?: --live)?$`)

// Match our subcommand, not other tools' scripts such as claude-hook.sh.
var manualCommand = regexp.MustCompile(`\sclaude-hook(?:[\s;&|)'"]|$)`)

func Claude(args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "doctor" {
		return claudeSettings(args, out, &Hook{})
	}
	return locked(func() error { return claudeSettings(args, out, &Hook{}) })
}

func claudeSettings(args []string, out io.Writer, status *Hook) error {
	if len(args) != 1 || (args[0] != "uninstall-hooks" && args[0] != "doctor") {
		return errors.New("usage: tokendefrag claude uninstall-hooks | doctor")
	}
	action := args[0]
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, ".claude")
	}
	if !filepath.IsAbs(dir) {
		return errors.New("CLAUDE_CONFIG_DIR must be absolute")
	}
	path := filepath.Join(dir, "settings.json")
	info, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var original []byte
	settings := map[string]any{}
	if info != nil {
		if !info.Mode().IsRegular() {
			return errors.New("expected a regular settings.json; refusing symlinks")
		}
		original, err = os.ReadFile(path)
		if err != nil {
			return err
		}
		decoder := json.NewDecoder(bytes.NewReader(original))
		decoder.UseNumber()
		if !jsontext.Value(original).IsValid() || decoder.Decode(&settings) != nil || settings == nil {
			return errors.New("expected a JSON object with unique keys in settings.json; unchanged")
		}
	}
	hooks, ok := settings["hooks"].(map[string]any)
	if _, exists := settings["hooks"]; exists && !ok {
		return errors.New("invalid hooks object; settings unchanged")
	}
	if hooks == nil {
		hooks = map[string]any{}
	}
	groups, ok := hooks["PostToolUse"].([]any)
	if _, exists := hooks["PostToolUse"]; exists && !ok {
		return errors.New("invalid PostToolUse array; settings unchanged")
	}
	index := -1
	mode := "absent"
	for i, raw := range groups {
		group, _ := raw.(map[string]any)
		entries, ok := group["hooks"].([]any)
		if !ok {
			return errors.New("invalid PostToolUse group; settings unchanged")
		}
		for _, entry := range entries {
			hook, _ := entry.(map[string]any)
			command, _ := hook["command"].(string)
			if !strings.HasSuffix(command, hookMarker) {
				if manualCommand.MatchString(command) {
					status.Manual = true
				}
				continue
			}
			if index >= 0 || len(entries) != 1 || len(group) != 2 || group["matcher"] != "^Bash$" ||
				len(hook) != 3 || hook["type"] != "command" || hook["timeout"] != json.Number("5") ||
				!managedCommand.MatchString(strings.TrimSuffix(command, hookMarker)) {
				return errors.New("modified or duplicate TokenDefrag group; inspect settings manually")
			}
			index, mode = i, "installed"
		}
	}
	if action == "doctor" {
		status.Mode = mode
		fmt.Fprintf(out, "Settings: %s\nManaged Bash hook: %s\n", path, mode)
		if mode == "installed" || status.Manual {
			fmt.Fprintln(out, "This hook no longer does anything. Remove it with `tokendefrag claude uninstall-hooks`, or by hand if you added it yourself.")
		}
		return nil
	}
	if index < 0 {
		fmt.Fprintln(out, "No managed Bash hook installed.")
		return nil
	}
	groups = append(groups[:index], groups[index+1:]...)
	if len(groups) == 0 {
		delete(hooks, "PostToolUse")
	} else {
		hooks["PostToolUse"] = groups
	}
	if len(hooks) == 0 {
		delete(settings, "hooks")
	} else {
		settings["hooks"] = hooks
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if !bytes.Equal(original, data) {
		if err := replaceFile(path, original, data); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "Managed Bash hook: removed (%s). Start a new Claude Code session.\n", path)
	return nil
}

func replaceFile(path string, original, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tokendefrag-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if original == nil {
		// A concurrent first install must never replace a newly created file.
		return os.Link(f.Name(), path)
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, original) {
		return errors.New("settings changed during update; retry")
	}
	return os.Rename(f.Name(), path)
}
