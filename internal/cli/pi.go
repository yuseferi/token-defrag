package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/yuseferi/token-defrag/internal/shadow"
	piplugin "github.com/yuseferi/token-defrag/plugins/pi"
)

// runPi loads the bundled extension for this child only. Unlike the global
// mode, live is an explicit per-session opt-in; global off always wins.
func runPi(args []string, stderr io.Writer) int {
	mode := shadow.ModeShadow
	for len(args) > 0 && (args[0] == "--live" || args[0] == "--shadow") {
		mode, args = strings.TrimPrefix(args[0], "--"), args[1:]
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}

	path, err := exec.LookPath("pi")
	if err != nil {
		fmt.Fprintln(stderr, "tokendefrag: pi was not found on PATH")
		return 127
	}

	env := os.Environ()
	if shadow.ReadMode() != shadow.ModeOff {
		binary, err := os.Executable()
		if err != nil {
			fmt.Fprintln(stderr, "tokendefrag: could not locate the current executable")
			return 1
		}
		dir, err := os.MkdirTemp("", "tokendefrag-pi-*")
		if err != nil {
			fmt.Fprintln(stderr, "tokendefrag: could not stage the Pi extension")
			return 1
		}
		defer os.RemoveAll(dir)
		extension, err := filepath.Abs(filepath.Join(dir, "index.ts"))
		if err != nil {
			fmt.Fprintln(stderr, "tokendefrag: could not stage the Pi extension")
			return 1
		}
		if err := os.WriteFile(extension, []byte(piplugin.Source), 0o600); err != nil {
			fmt.Fprintln(stderr, "tokendefrag: could not stage the Pi extension")
			return 1
		}
		args = append([]string{"-e", extension}, args...)
		// Do not inherit a stale binary path or a live opt-in from another session.
		env = piEnv(env, "TOKENDEFRAG_BIN", binary)
		env = piEnv(env, "TOKENDEFRAG_PI_MODE", mode)
	}

	command := exec.Command(path, args...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	command.Env = env
	// The foreground terminal sends interrupts directly to Pi. For a non-TTY
	// caller, forward interrupts; always forward termination and hangup.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	if err := command.Start(); err != nil {
		fmt.Fprintln(stderr, "tokendefrag: could not start pi")
		return 1
	}
	done := make(chan struct{})
	forwarderDone := make(chan struct{})
	interactive := isTerminal(os.Stdin)
	go func() {
		defer close(forwarderDone)
		for {
			select {
			case sig := <-signals:
				if sig != os.Interrupt || !interactive {
					_ = command.Process.Signal(sig)
				}
			case <-done:
				return
			}
		}
	}()
	err = command.Wait()
	close(done)
	<-forwarderDone
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
		return exit.ExitCode()
	}
	if err != nil {
		return 1
	}
	return 0
}

// piEnv replaces every inherited copy, preserving all unrelated variables.
func piEnv(env []string, key, value string) []string {
	prefix := key + "="
	filtered := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			filtered = append(filtered, entry)
		}
	}
	return append(filtered, prefix+value)
}
