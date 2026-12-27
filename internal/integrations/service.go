// Package integrations shares configuration and installation logic between
// the CLI and local dashboard. It never starts agent sessions.
package integrations

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"

	"github.com/yuseferi/token-defrag/internal/shadow"
	plugin "github.com/yuseferi/token-defrag/plugins/opencode"
)

type Hook struct {
	Mode            string `json:"mode"`
	Manual          bool   `json:"manual"`
	Disabled        bool   `json:"disabled"`
	DifferentBinary bool   `json:"differentBinary"`
}

// State reports configuration, not proof that an agent has loaded it.
type State struct {
	Mode     string `json:"mode"`
	Claude   Hook   `json:"claude"`
	OpenCode string `json:"opencode"`
}

type Change struct {
	Target   string `json:"target"`
	Action   string `json:"action"`
	Expected State  `json:"expected"`
}

var binaryLine = regexp.MustCompile(`(?m)^const defaultBinary = "(?:[^"\\\n]|\\.)*"$`)

func knownPlugin(data []byte) bool {
	// The original installer only substituted the executable path.
	normalized := binaryLine.ReplaceAllString(string(data), `const defaultBinary = "tokendefrag"`)
	return normalized == plugin.Source
}

func Inspect() State {
	s := State{Mode: shadow.ReadMode(), OpenCode: "absent"}
	if err := claudeSettings([]string{"doctor"}, io.Discard, &s.Claude); err != nil {
		s.Claude.Mode = "unknown"
	}
	path := filepath.Join(OpenCodePluginDir(), "index.ts")
	if info, err := os.Lstat(path); !os.IsNotExist(err) {
		s.OpenCode = "unknown"
		if err == nil && info.Mode().IsRegular() {
			if data, err := os.ReadFile(path); err == nil && knownPlugin(data) {
				s.OpenCode = "installed"
			}
		}
	}
	return s
}

// Serialize CLI and dashboard edits across processes. The lock is released
// automatically even if a process exits in the middle of a change.
func locked(change func() error) error {
	home := shadow.Home()
	if !filepath.IsAbs(home) {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(home, "settings.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	return change()
}

func SetMode(mode string) error { return locked(func() error { return shadow.WriteMode(mode) }) }

var ErrConflict = errors.New("settings changed; refresh and try again")

func Apply(c Change) error {
	return locked(func() error {
		state := Inspect()
		if state != c.Expected {
			return ErrConflict
		}
		switch c.Target {
		case "global":
			if c.Action == "pause" {
				return shadow.WriteMode(shadow.ModeOff)
			}
			if c.Action == "resume" && state.Mode == shadow.ModeOff {
				return shadow.WriteMode(shadow.ModeShadow)
			}
			if state.Mode != shadow.ModeOff && (c.Action == shadow.ModeLive || c.Action == shadow.ModeShadow) {
				return shadow.WriteMode(c.Action)
			}
		case "claude":
			if state.Claude.Mode == "unknown" || state.Claude.Manual {
				return os.ErrInvalid
			}
			args := []string{"install-hooks"}
			switch c.Action {
			case "uninstall":
				args = []string{"uninstall-hooks"}
			case "live":
				if state.Mode == shadow.ModeOff || state.Claude.Mode == "absent" {
					return os.ErrInvalid
				}
				args = append(args, "--live")
			case "shadow":
			default:
				return os.ErrInvalid
			}
			return claudeSettings(args, io.Discard, &Hook{})
		case "opencode":
			if c.Action == "install" || c.Action == "uninstall" {
				return openCode([]string{c.Action}, io.Discard)
			}
		}
		return os.ErrInvalid
	})
}
