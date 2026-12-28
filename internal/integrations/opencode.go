package integrations

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	opencodeplugin "github.com/yuseferi/token-defrag/plugins/opencode"
)

// StableBinary returns the path the plugin should start. A package manager
// installs each version in its own directory and links it from a bin
// directory on PATH; the link survives upgrades while the versioned target
// is removed, so the link is preferred when it points at this binary.
func StableBinary(executable string) string {
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return executable
	}
	if found, err := exec.LookPath("tokendefrag"); err == nil {
		if found, err = filepath.Abs(found); err == nil {
			if target, err := filepath.EvalSymlinks(found); err == nil && target == resolved {
				return found
			}
		}
	}
	return resolved
}

// OpenCodePluginDir is where `opencode install` writes the plugin.
func OpenCodePluginDir() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "opencode", "plugins", "tokendefrag")
}

func OpenCode(args []string, stdout io.Writer) error {
	return locked(func() error { return openCode(args, stdout) })
}

func openCode(args []string, stdout io.Writer) error {
	if len(args) != 1 || (args[0] != "install" && args[0] != "uninstall" && args[0] != "refresh") {
		return fmt.Errorf("usage: tokendefrag opencode install|uninstall|refresh")
	}
	dir := OpenCodePluginDir()
	target := filepath.Join(dir, "index.ts")
	if !filepath.IsAbs(target) {
		return os.ErrInvalid
	}
	info, err := os.Lstat(target)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var original []byte
	if info != nil {
		if !info.Mode().IsRegular() {
			return os.ErrInvalid
		}
		original, err = os.ReadFile(target)
		if err != nil {
			return err
		}
		if pluginStatus(original) == "unknown" {
			return fmt.Errorf("unrecognized OpenCode plugin; inspect index.ts before replacing it")
		}
	}
	if args[0] == "refresh" {
		// Package upgrades run this: only an existing install is rewritten.
		if _, err := os.Stat(target); err != nil {
			return nil
		}
	}
	if args[0] == "uninstall" {
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return err
		}
		_ = os.Remove(dir)
		fmt.Fprintln(stdout, "Removed the TokenDefrag OpenCode plugin. OpenCode reloads plugins on its own.")
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	executable = StableBinary(executable)
	source := strings.Replace(opencodeplugin.Source, `defaultBinary = "tokendefrag"`, fmt.Sprintf("defaultBinary = %q", executable), 1)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := replaceFile(target, original, []byte(source)); err != nil {
		return err
	}
	if args[0] == "refresh" {
		fmt.Fprintf(stdout, "Refreshed the TokenDefrag OpenCode plugin at %s (binary %s).\n", target, executable)
		return nil
	}
	fmt.Fprintf(stdout, "Installed the TokenDefrag OpenCode plugin at %s\n", target)
	fmt.Fprintln(stdout, "OpenCode loads it on its next reload. Shadow mode is the default; `tokendefrag live on` enables rewriting.")
	fmt.Fprintln(stdout, "If it does not load, add that directory to \"plugins\" in opencode.json.")
	return nil
}
