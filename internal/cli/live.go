package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	opencodeplugin "github.com/yuseferi/token-defrag/plugins/opencode"

	"github.com/yuseferi/token-defrag/internal/opencode"
	"github.com/yuseferi/token-defrag/internal/proxy"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/shadow"
)

// retentionDays is how long saved state and stored originals are kept.
const retentionDays = 30

// runClaude starts Claude Code with ANTHROPIC_BASE_URL pointing at a local
// proxy that lives as long as the child. A leading --live or --shadow chooses
// the mode for this session; every other argument passes through to Claude Code.
func runClaude(args []string, stderr io.Writer) int {
	override := ""
	for len(args) > 0 && (args[0] == "--live" || args[0] == "--shadow") {
		override, args = strings.TrimPrefix(args[0], "--"), args[1:]
	}
	binary := os.Getenv("TOKENDEFRAG_CLAUDE")
	if binary == "" {
		binary = "claude"
	}
	path, err := exec.LookPath(binary)
	if err != nil {
		fmt.Fprintln(stderr, "tokendefrag: claude was not found on PATH")
		return 127
	}
	command := exec.Command(path, args...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	command.Env = os.Environ()
	var server *proxy.Server
	var engine *shadow.Engine
	switch {
	case shadow.ReadMode() == shadow.ModeOff:
	case os.Getenv("CLAUDE_CODE_USE_BEDROCK") != "" || os.Getenv("CLAUDE_CODE_USE_VERTEX") != "":
		fmt.Fprintln(stderr, "tokendefrag: Bedrock and Vertex sessions are not supported by the proxy yet; starting Claude Code unchanged.")
	default:
		table, err := loadPrices("")
		if err != nil {
			fmt.Fprintln(stderr, "tokendefrag:", err)
			return 1
		}
		upstream := strings.TrimRight(os.Getenv("ANTHROPIC_BASE_URL"), "/")
		if upstream == "" {
			upstream = proxy.DefaultUpstream
		}
		if shadow.Retain(shadow.Home(), retentionDays*24*time.Hour) > 0 {
			fmt.Fprintf(stderr, "tokendefrag: removed saved state older than %d days.\n", retentionDays)
		}
		engine = shadow.NewLive(table, rules.ConfigFromEnv())
		server, err = proxy.Start(proxy.Options{Upstream: upstream, Engine: engine, Mode: sessionMode(override)})
		if err != nil {
			fmt.Fprintln(stderr, "tokendefrag: could not start the local proxy; starting Claude Code unchanged.")
			engine = nil
		} else {
			command.Env = append(command.Env, "ANTHROPIC_BASE_URL="+server.URL, "TOKENDEFRAG_CLAUDE_PROXY=1")
			if sessionMode(override)() == shadow.ModeLive {
				fmt.Fprintln(stderr, "tokendefrag: LIVE mode (experimental): old turns and bulky output are condensed before they are sent. Originals are kept in "+shadow.Home()+"; `tokendefrag off` bypasses at once, `tokendefrag stats` shows the effect.")
			} else {
				fmt.Fprintln(stderr, "tokendefrag: shadow mode, requests are forwarded unchanged. Run `tokendefrag stats` afterwards.")
			}
		}
	}
	// The terminal delivers Ctrl-C to Claude Code directly; this process stays
	// alive to finish the shadow records and pass on termination requests.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	if err := command.Start(); err != nil {
		fmt.Fprintln(stderr, "tokendefrag: could not start claude")
		return 1
	}
	// From a terminal, Ctrl-C reaches the whole foreground process group, so
	// Claude Code already has it. Without a terminal (scripts, supervisors)
	// an interrupt sent to this process is passed on, so the child never
	// outlives it.
	interactive := isTerminal(os.Stdin)
	go func() {
		for sig := range signals {
			if command.Process != nil && (sig != os.Interrupt || !interactive) {
				_ = command.Process.Signal(sig)
			}
		}
	}()
	err = command.Wait()
	if server != nil {
		_ = server.Close()
	}
	if engine != nil {
		engine.Save()
	}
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

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// sessionMode applies a --live or --shadow choice for one session on top of
// the mode file. `tokendefrag off` always wins, at once.
func sessionMode(override string) func() string {
	file := cachedMode()
	return func() string {
		mode := file()
		if mode == shadow.ModeOff || override == "" {
			return mode
		}
		return override
	}
}

// cachedMode rereads the mode file at most once a second. Proxy handlers
// call it concurrently.
func cachedMode() func() string {
	var mu sync.Mutex
	var mode string
	var checked time.Time
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(checked) > time.Second {
			mode, checked = shadow.ReadMode(), time.Now()
		}
		return mode
	}
}

func runStats(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("stats", flag.ContinueOnError)
	flags.SetOutput(stderr)
	sinceText := flags.String("since", "30d", "date or duration; 0d for everything")
	machine := flags.Bool("json", false, "JSON report")
	openCodeDB := flags.String("opencode-db", opencode.DefaultDB(), "OpenCode database to read rewritten calls' usage from")
	pricesPath := flags.String("prices", "", "local YAML table")
	if err := flags.Parse(args); err != nil {
		return err
	}
	since := time.Time{}
	if *sinceText != "0d" {
		parsed, err := parseSince(*sinceText, time.Now())
		if err != nil {
			return err
		}
		since = parsed
	}
	stats, err := shadow.ReadStats(filepath.Join(shadow.Home(), "stats", "ledger.jsonl"), since)
	if err != nil {
		return fmt.Errorf("could not read the local ledger")
	}
	stats.Since = *sinceText
	if stats.OpenCodeRewrites() > 0 {
		if _, err := os.Stat(*openCodeDB); err == nil {
			if err := attachOpenCodeUsage(&stats, *openCodeDB, *pricesPath, since, stderr); err != nil {
				fmt.Fprintf(stderr, "tokendefrag: OpenCode usage not read: %v\n", err)
			}
		}
	}
	if *machine {
		return writeJSON(stdout, stats)
	}
	return shadow.WriteText(stdout, stats)
}

// inferRates is replaceable in tests.
var inferRates = opencode.InferRates

// attachOpenCodeUsage prices OpenCode rewrites from the usage OpenCode
// recorded, inferring prices for unlisted models from OpenCode's recorded
// costs the same way estimate does.
func attachOpenCodeUsage(stats *shadow.Stats, db, pricesPath string, since time.Time, stderr io.Writer) error {
	table, err := loadPrices(pricesPath)
	if err != nil {
		return err
	}
	var cutoff *time.Time
	if !since.IsZero() {
		cutoff = &since
	}
	rates, err := inferRates(db, cutoff)
	if err != nil {
		fmt.Fprintln(stderr, "tokendefrag: OpenCode price inference failed; models outside the price table stay unpriced")
	}
	for _, rate := range rates {
		if _, _, known := table.Lookup(rate.Model); !known {
			table.AddInferred(rate.Provider+"/"+rate.Model, rate.Price)
		}
	}
	return shadow.AttachOpenCodeUsage(stats, db, table)
}

// stableBinary returns the path the plugin should start. A package manager
// installs each version in its own directory and links it from a bin
// directory on PATH; the link survives upgrades while the versioned target
// is removed, so the link is preferred when it points at this binary.
func stableBinary(executable string) string {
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

func runOpenCode(args []string, stdout io.Writer) error {
	if len(args) != 1 || (args[0] != "install" && args[0] != "uninstall" && args[0] != "refresh") {
		return fmt.Errorf("usage: tokendefrag opencode install|uninstall|refresh")
	}
	dir := OpenCodePluginDir()
	target := filepath.Join(dir, "index.ts")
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
	executable = stableBinary(executable)
	source := strings.Replace(opencodeplugin.Source, `defaultBinary = "tokendefrag"`, fmt.Sprintf("defaultBinary = %q", executable), 1)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(target, []byte(source), 0o644); err != nil {
		return err
	}
	if args[0] == "refresh" {
		fmt.Fprintf(stdout, "Refreshed the TokenDefrag OpenCode plugin at %s (binary %s). Restart OpenCode to load it.\n", target, executable)
		return nil
	}
	fmt.Fprintf(stdout, "Installed the TokenDefrag OpenCode plugin at %s\n", target)
	fmt.Fprintln(stdout, "OpenCode loads it on its next reload. Shadow mode is the default; `tokendefrag live on` enables rewriting.")
	fmt.Fprintln(stdout, "If it does not load, add that directory to \"plugins\" in opencode.json.")
	return nil
}
