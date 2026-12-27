// Package integrations shares configuration and installation logic between
// the CLI and local dashboard. It never starts agent sessions.
package integrations

import (
	"crypto/sha256"
	"errors"
	"fmt"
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
	CleanupOnly  bool   `json:"cleanupOnly"`
	Mode         string `json:"mode"`
	Claude       Hook   `json:"claude"`
	OpenCode     string `json:"opencode"`
	OpenCodeMode string `json:"opencodeMode,omitempty"`
}

type Change struct {
	Target   string `json:"target"`
	Action   string `json:"action"`
	Expected State  `json:"expected"`
}

var binaryLine = regexp.MustCompile(`(?m)^const defaultBinary = "(?:[^"\\\n]|\\.)*"$`)

func pluginStatus(data []byte) string {
	// The original installer only substituted the executable path.
	normalized := binaryLine.ReplaceAllString(string(data), `const defaultBinary = "tokendefrag"`)
	if normalized == plugin.Source {
		return "installed"
	}
	// Recognize only the exact plugins from earlier releases for a safe upgrade.
	switch fmt.Sprintf("%x", sha256.Sum256([]byte(normalized))) {
	case "9acf87b7ecc2a3817b5de71cb760318b9e976ec1c123d44fa41896ab37f97567", // v0.1.0 to v0.3.1
		"4686114e193eae578fcdf4eb9876845e4ed77dfa76f8e09b48df797d5649575e", // v0.4.0 and v0.4.1
		"45b14bac50ec1e6039c02fabf6e7c2162c2273dbb16f60a7bf6e591f86918040": // v0.5.0 to v0.12.0
		return "upgrade"
	}
	return "unknown"
}

func Inspect() State {
	s := State{Mode: shadow.ReadMode(), OpenCode: "absent", CleanupOnly: shadow.CleanupOnly()}
	if err := claudeSettings([]string{"doctor"}, io.Discard, &s.Claude); err != nil {
		s.Claude.Mode = "unknown"
	}
	path := filepath.Join(OpenCodePluginDir(), "index.ts")
	if info, err := os.Lstat(path); !os.IsNotExist(err) {
		s.OpenCode = "unknown"
		if err == nil && info.Mode().IsRegular() {
			if data, err := os.ReadFile(path); err == nil {
				s.OpenCode = pluginStatus(data)
				if s.OpenCode == "installed" {
					s.OpenCodeMode = shadow.OpenCodeMode()
				}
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

// The explicit CLI live on/off commands continue to target both integrations.
func SetSharedMode(mode string) error {
	return locked(func() error {
		if err := shadow.WriteMode(mode); err != nil {
			return err
		}
		err := os.Remove(filepath.Join(shadow.Home(), "opencode-mode"))
		if os.IsNotExist(err) {
			return nil
		}
		return err
	})
}

var ErrConflict = errors.New("settings changed; refresh and try again")

func Apply(c Change) error {
	return locked(func() error {
		state := Inspect()
		if state != c.Expected {
			return ErrConflict
		}
		switch c.Target {
		case "trim":
			if c.Action == "enabled" || c.Action == "disabled" {
				return shadow.SetCleanupOnly(c.Action == "disabled")
			}
		case "global":
			if c.Action == "pause" {
				return shadow.WriteMode(shadow.ModeOff)
			}
			if c.Action == "resume" && state.Mode == shadow.ModeOff {
				return shadow.WriteMode(shadow.ModeShadow)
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
			if c.Action == "install" && state.OpenCode == "absent" {
				// A new dashboard install always starts in measure-only mode,
				// even when live rewriting was enabled for another integration.
				if err := shadow.SetOpenCodeMode(shadow.ModeShadow); err != nil {
					return err
				}
			}
			if state.OpenCode == "installed" && state.Mode != shadow.ModeOff && (c.Action == shadow.ModeShadow || c.Action == shadow.ModeLive) {
				return shadow.SetOpenCodeMode(c.Action)
			}
			if c.Action == "install" || c.Action == "uninstall" {
				return openCode([]string{c.Action}, io.Discard)
			}
		}
		return os.ErrInvalid
	})
}
