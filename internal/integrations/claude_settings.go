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

	"github.com/yuseferi/token-defrag/internal/shadow"
)

// Keep the marker in a shell comment so Claude sees only documented fields.
const hookMarker = " # tokendefrag:managed-bash-v1"

// Only update the exact shell form we generate. Preserve user-edited commands
// even when they still carry our marker.
var managedCommand = regexp.MustCompile(`^'/(?:[^'\r\n]|'\\'')*' claude-hook(?: --live)?$`)

// Match our subcommand, not other tools' scripts such as claude-hook.sh.
var manualCommand = regexp.MustCompile(`\sclaude-hook(?:[\s;&|)'"]|$)`)

func hookCommand(binary string, live bool) string {
	command := "'" + strings.ReplaceAll(binary, "'", "'\\''") + "' claude-hook"
	if live {
		command += " --live"
	}
	return command + hookMarker
}

func bashHook(binary string, live bool) map[string]any {
	return map[string]any{"matcher": "^Bash$", "hooks": []any{map[string]any{
		"type": "command", "command": hookCommand(binary, live), "timeout": 5,
	}}}
}

func Claude(args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "doctor" {
		return claudeSettings(args, out, &Hook{})
	}
	return locked(func() error { return claudeSettings(args, out, &Hook{}) })
}

func claudeSettings(args []string, out io.Writer, status *Hook) error {
	if len(args) == 0 || (args[0] != "install-hooks" && args[0] != "uninstall-hooks" && args[0] != "doctor") {
		return os.ErrInvalid
	}
	action := args[0]
	live := action == "install-hooks" && len(args) == 2 && args[1] == "--live"
	if len(args) != 1 && !live {
		return errors.New("usage: tokendefrag claude install-hooks [--live] | uninstall-hooks | doctor")
	}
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
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	binary = StableBinary(binary)
	if strings.ContainsAny(binary, "\r\n") {
		return errors.New("unsupported binary path")
	}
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
				if action == "install-hooks" && status.Manual {
					return errors.New("existing manual claude-hook detected; remove it before installing")
				}
				continue
			}
			if index >= 0 || len(entries) != 1 || len(group) != 2 || group["matcher"] != "^Bash$" ||
				len(hook) != 3 || hook["type"] != "command" || hook["timeout"] != json.Number("5") ||
				!managedCommand.MatchString(strings.TrimSuffix(command, hookMarker)) {
				return errors.New("modified or duplicate TokenDefrag group; inspect settings manually")
			}
			index, mode = i, "shadow"
			if strings.HasSuffix(command, " --live"+hookMarker) {
				mode = "live"
			}
			if action == "doctor" && command != hookCommand(binary, mode == "live") {
				status.DifferentBinary = true
				fmt.Fprintln(out, "Warning: configured executable differs from this build. Reinstall to update it.")
			}
		}
	}
	if action == "doctor" {
		status.Mode = mode
		status.Disabled = settings["disableAllHooks"] == true
		fmt.Fprintf(out, "Settings: %s\nManaged Bash hook: %s\n", path, mode)
		if settings["disableAllHooks"] == true || shadow.ReadMode() == shadow.ModeOff {
			fmt.Fprintln(out, "Disabled by Claude settings or tokendefrag off.")
		}
		fmt.Fprintln(out, "Check /hooks in a new local Code session to verify runtime loading.")
		return nil
	}
	if action == "uninstall-hooks" {
		if index < 0 {
			fmt.Fprintln(out, "No managed Bash hook installed.")
			return nil
		}
		groups = append(groups[:index], groups[index+1:]...)
		mode = "removed"
	} else {
		mode = "shadow"
		if live {
			mode = "live"
		}
		if index < 0 {
			groups = append(groups, bashHook(binary, live))
		} else {
			groups[index] = bashHook(binary, live)
		}
	}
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
	fmt.Fprintf(out, "Managed Bash hook: %s (%s). Start a new local Code session.\n", mode, path)
	if action == "install-hooks" {
		fmt.Fprintln(out, "Deprecated: this hook only shortens Bash output and saves very little. For long Claude Code CLI sessions use `tokendefrag claude --live`; remove the hook with `tokendefrag claude uninstall-hooks`.")
	}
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
