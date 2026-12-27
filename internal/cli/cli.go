// Package cli implements the tokendefrag command-line interface.
package cli

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yuseferi/token-defrag/internal/codex"
	"github.com/yuseferi/token-defrag/internal/dashboard"
	"github.com/yuseferi/token-defrag/internal/estimate"
	"github.com/yuseferi/token-defrag/internal/integrations"
	"github.com/yuseferi/token-defrag/internal/opencode"
	"github.com/yuseferi/token-defrag/internal/pi"
	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/proxy"
	"github.com/yuseferi/token-defrag/internal/report"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/shadow"
)

func writeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

// Version is replaced by release builds with -ldflags.
var Version = "dev"

func init() {
	// `go install module@version` sets no ldflags; report the module version.
	if Version == "dev" {
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			Version = strings.TrimPrefix(info.Main.Version, "v")
		}
	}
}

//go:embed prices.yaml
var bundled embed.FS

const help = `TokenDefrag - understand and reduce long coding-agent context costs

Shadow mode: TokenDefrag measures what it would save and changes nothing.
No model calls, no telemetry, nothing leaves this machine.

Usage:
  tokendefrag dashboard [--port N] [--no-open]  open the local dashboard
  tokendefrag estimate [flags]          offline estimate from past sessions
  tokendefrag claude install-hooks [--live]  configure native Bash hooks for CLI and Desktop Code
  tokendefrag claude --native [--live] [args...]  experimental native request optimization
  tokendefrag claude export-native [--live] DIR  create a local Claude plugin marketplace
  tokendefrag claude doctor | uninstall-hooks  inspect or remove the native integration
  tokendefrag claude [--live|--shadow] [claude args...]   run Claude Code through the local proxy
  tokendefrag claude-hook [--live]      handle one Claude Code Bash PostToolUse event (experimental)
  tokendefrag pi [--live|--shadow] [--] [pi args...]      run Pi with the bundled extension (Pi 1.7.0 hook required)
  tokendefrag opencode install          install or update the OpenCode V2 plugin
  tokendefrag opencode refresh          update the plugin only if installed (run on upgrade)
  tokendefrag opencode uninstall        remove it
  tokendefrag stats [--since 7d] [--json]
  tokendefrag live on | off             condense requests (experimental), or only measure
  tokendefrag off | on                  pause all processing, or resume configured integrations
  tokendefrag eval run --mock           paired benchmark, offline against a mock model
  tokendefrag eval run --budget 5 --yes paired benchmark with Claude Code (TOKENDEFRAG_EVAL_API_KEY)
  tokendefrag doctor [--root PATH]
  tokendefrag purge --yes
  tokendefrag version

  tdf is the short alias for tokendefrag.

Estimate flags:
  --agent NAME       claude, opencode, codex, pi, or all (default all that exist)
  --root PATH        Claude Code transcript file or root (default ~/.claude/projects)
  --opencode-db PATH OpenCode database (default ~/.local/share/opencode/opencode.db)
  --codex-home PATH  Codex state directory (default $CODEX_HOME or ~/.codex)
  --pi-dir PATH      Pi agent directory (default ~/.pi/agent)
  --since DATE       YYYY-MM-DD, 7d, 30d, or 24h (default 30d)
  --project TEXT     Filter by project directory substring (never printed)
  --threshold N      Context trigger in tokens (default 200000)
  --provider NAME    anthropic (the only Phase 0 provider)
  --prices PATH      Use a local price table (default embedded prices.yaml)
  --no-infer-prices  Do not price unknown models from recorded costs
  --top N            Largest sessions to list (default 8, 0 hides them)
  --verbose          Add safety counters, cache-rebuild detail, and assumptions
  --json             Machine-readable full report

Live mode (experimental) condenses requests for Claude Code and OpenCode; it is off until you enable it.
`

// Main runs a command and returns a process exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(stdout, help)
		return 0
	}
	switch args[0] {
	case "dashboard":
		flags := flag.NewFlagSet("dashboard", flag.ContinueOnError)
		flags.SetOutput(stderr)
		port := flags.Int("port", 0, "loopback port (default: automatically selected)")
		noOpen := flags.Bool("no-open", false, "print a private URL instead of opening the browser")
		if err := flags.Parse(args[1:]); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		if flags.NArg() != 0 || *port < 0 || *port > 65535 {
			fmt.Fprintln(stderr, "usage: tokendefrag dashboard [--port N] [--no-open]")
			return 2
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if err := dashboard.Run(ctx, *port, !*noOpen, Version, stdout); err != nil {
			fmt.Fprintln(stderr, "tokendefrag:", err)
			return 1
		}
		return 0
	case "estimate":
		if err := runEstimate(args[1:], stdout, stderr); err != nil {
			fmt.Fprintln(stderr, "tokendefrag:", err)
			return 1
		}
		return 0
	case "doctor":
		if err := runDoctor(args[1:], stdout); err != nil {
			fmt.Fprintln(stderr, "tokendefrag:", err)
			return 1
		}
		return 0
	case "purge":
		if err := runPurge(args[1:], stdout); err != nil {
			fmt.Fprintln(stderr, "tokendefrag:", err)
			return 1
		}
		return 0
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, Version)
		return 0
	case "claude":
		if len(args) > 1 && args[1] == "export-native" {
			if err := exportNative(args[2:], stdout); err != nil {
				fmt.Fprintln(stderr, "tokendefrag:", err)
				return 1
			}
			return 0
		}
		if len(args) > 1 && (args[1] == "install-hooks" || args[1] == "uninstall-hooks" || args[1] == "doctor") {
			if err := integrations.Claude(args[1:], stdout); err != nil {
				fmt.Fprintln(stderr, "tokendefrag:", err)
				return 1
			}
			return 0
		}
		return runClaude(args[1:], stderr)
	case "claude-hook":
		return runClaudeHook(args[1:], os.Stdin, stdout, stderr)
	case "claude-native-stdio", "claude-native-bash":
		if os.Getenv("TOKENDEFRAG_CLAUDE_NATIVE") == "" {
			hook := integrations.Inspect().Claude
			if hook.Manual || hook.Mode != "absent" {
				return 0
			}
		}
		if args[0] == "claude-native-bash" {
			return handleClaudeHook(args[1:], os.Stdin, stdout, stderr, true)
		}
		table, err := loadPrices("")
		if err != nil {
			return 0
		}
		proxy.Native(shadow.NewLive(table, rules.ConfigFromEnv()), os.Stdin, stdout)
		return 0
	case "pi":
		return runPi(args[1:], stderr)
	case "stats":
		if err := runStats(args[1:], stdout, stderr); err != nil {
			fmt.Fprintln(stderr, "tokendefrag:", err)
			return 1
		}
		return 0
	case "off", "on":
		mode := shadow.ModeShadow
		if args[0] == "off" {
			mode = shadow.ModeOff
		}
		if err := integrations.SetMode(mode); err != nil {
			fmt.Fprintln(stderr, "tokendefrag:", err)
			return 1
		}
		if mode == shadow.ModeOff {
			fmt.Fprintln(stdout, "TokenDefrag is off: proxies pass requests straight through and the plugin stops measuring.")
		} else {
			fmt.Fprintf(stdout, "Processing resumed. Global default: shadow. OpenCode: %s. Explicit live sessions and hooks can resume optimization.\n", shadow.OpenCodeMode())
		}
		return 0
	case "live", "shadow":
		// `shadow off` means live, as in the original design: stop only measuring.
		on := (args[0] == "live" && len(args) == 2 && args[1] == "on") || (args[0] == "shadow" && len(args) == 2 && args[1] == "off")
		off := (args[0] == "live" && len(args) == 2 && args[1] == "off") || (args[0] == "shadow" && len(args) == 2 && args[1] == "on")
		switch {
		case on:
			if err := integrations.SetSharedMode(shadow.ModeLive); err != nil {
				fmt.Fprintln(stderr, "tokendefrag:", err)
				return 1
			}
			fmt.Fprintln(stdout, "Live mode on (experimental): `tokendefrag claude` can condense old turns and tool output.")
			fmt.Fprintln(stdout, "The updated OpenCode plugin can shorten fresh text tool results.")
			fmt.Fprintln(stdout, "Recovery files are kept under "+shadow.Home()+".")
			fmt.Fprintln(stdout, "`tokendefrag live off` restores shadow mode except for explicit --live hooks; `tokendefrag off` bypasses everything.")
			return 0
		case off:
			if err := integrations.SetSharedMode(shadow.ModeShadow); err != nil {
				fmt.Fprintln(stderr, "tokendefrag:", err)
				return 1
			}
			fmt.Fprintln(stdout, "Shadow mode on. Explicit --live hooks keep their own mode.")
			return 0
		}
		fmt.Fprintln(stderr, "tokendefrag: usage: tokendefrag live on|off")
		return 2
	case "engine":
		if len(args) != 2 || args[1] != "--stdio" {
			fmt.Fprintln(stderr, "tokendefrag: usage: tokendefrag engine --stdio")
			return 2
		}
		table, err := loadPrices("")
		if err != nil {
			fmt.Fprintln(stderr, "tokendefrag:", err)
			return 1
		}
		shadow.Retain(shadow.Home(), retentionDays*24*time.Hour)
		if err := shadow.NewLive(table, rules.ConfigFromEnv()).ServeStdio(os.Stdin, stdout); err != nil {
			return 1
		}
		return 0
	case "opencode":
		if err := integrations.OpenCode(args[1:], stdout); err != nil {
			fmt.Fprintln(stderr, "tokendefrag:", err)
			return 1
		}
		return 0
	case "eval":
		if err := runEval(args[1:], stdout, stderr); err != nil {
			fmt.Fprintln(stderr, "tokendefrag:", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(stderr, "tokendefrag: unknown command %q\n\n%s", args[0], help)
		return 2
	}
}

func runEstimate(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("estimate", flag.ContinueOnError)
	flags.SetOutput(stderr)
	home, _ := os.UserHomeDir()
	defaultRoot := filepath.Join(home, ".claude", "projects")
	if configDir := os.Getenv("CLAUDE_CONFIG_DIR"); configDir != "" {
		defaultRoot = filepath.Join(configDir, "projects")
	}
	root := flags.String("root", defaultRoot, "local transcript root")
	agent := flags.String("agent", "all", "claude, opencode, codex, pi, or all")
	openCodeDB := flags.String("opencode-db", opencode.DefaultDB(), "OpenCode database")
	codexHome := flags.String("codex-home", codex.DefaultHome(), "Codex state directory")
	piDir := flags.String("pi-dir", pi.DefaultDir(), "Pi agent directory")
	noInfer := flags.Bool("no-infer-prices", false, "leave models outside the price table unpriced")
	sinceText := flags.String("since", "30d", "date or duration")
	project := flags.String("project", "", "project filter")
	threshold := flags.Int64("threshold", 200000, "context threshold")
	provider := flags.String("provider", "anthropic", "transcript provider")
	pricePath := flags.String("prices", "", "local YAML table")
	machine := flags.Bool("json", false, "JSON report")
	top := flags.Int("top", report.DefaultOptions().Top, "largest sessions to list")
	verbose := flags.Bool("verbose", false, "detailed report")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	// Pointing at one agent's history without naming an agent selects it.
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !set["agent"] {
		count := 0
		for _, v := range []struct{ flag, agent string }{{"root", "claude"}, {"opencode-db", "opencode"}, {"codex-home", "codex"}, {"pi-dir", "pi"}} {
			if set[v.flag] {
				count++
				*agent = v.agent
			}
		}
		if count != 1 {
			*agent = "all"
		}
	}
	var since *time.Time
	if *sinceText != "0d" {
		parsed, err := parseSince(*sinceText, time.Now())
		if err != nil {
			return err
		}
		since = &parsed
	}
	table, err := loadPrices(*pricePath)
	if err != nil {
		return err
	}
	config := rules.ConfigFromEnv()
	config.ThresholdTokens = *threshold
	value, err := estimate.Run(estimate.Options{Agent: *agent, OpenCodeDB: *openCodeDB, CodexHome: *codexHome, PiDir: *piDir, NoInferPrices: *noInfer, Root: *root, Since: since, SinceLabel: *sinceText,
		Project: *project, Provider: *provider, Prices: table, Rules: config})
	if err != nil {
		return err
	}
	if *machine {
		return report.JSON(stdout, value)
	}
	return report.TextWith(stdout, value, report.Options{Top: *top, Verbose: *verbose})
}

func loadPrices(path string) (*pricing.Table, error) {
	if path != "" {
		return pricing.LoadFile(path)
	}
	file, err := bundled.Open("prices.yaml")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return pricing.Load(file)
}

func parseSince(value string, now time.Time) (time.Time, error) {
	if date, err := time.Parse("2006-01-02", value); err == nil {
		return date, nil
	}
	invalid := func() (time.Time, error) {
		return time.Time{}, fmt.Errorf("--since must be YYYY-MM-DD, Nd, or Nh")
	}
	if value == "" {
		return invalid()
	}
	unit := value[len(value)-1]
	number, err := strconv.Atoi(value[:len(value)-1])
	if err != nil || number < 0 {
		return invalid()
	}
	switch unit {
	case 'd':
		if int64(number) > math.MaxInt64/int64(24*time.Hour) {
			return invalid()
		}
		return now.AddDate(0, 0, -number), nil
	case 'h':
		if int64(number) > math.MaxInt64/int64(time.Hour) {
			return invalid()
		}
		return now.Add(-time.Duration(number) * time.Hour), nil
	default:
		return invalid()
	}
}

func runDoctor(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	home, _ := os.UserHomeDir()
	defaultRoot := filepath.Join(home, ".claude", "projects")
	if configDir := os.Getenv("CLAUDE_CONFIG_DIR"); configDir != "" {
		defaultRoot = filepath.Join(configDir, "projects")
	}
	root := flags.String("root", defaultRoot, "transcript root")
	codexHome := flags.String("codex-home", codex.DefaultHome(), "Codex state directory")
	piDir := flags.String("pi-dir", pi.DefaultDir(), "Pi agent directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	info, err := os.Stat(*root)
	fmt.Fprintf(stdout, "TokenDefrag %s\n", Version)
	state := integrations.Inspect()
	fmt.Fprintln(stdout, "Global default:", state.Mode)
	if state.Mode == shadow.ModeOff {
		fmt.Fprintln(stdout, "Processing paused for all integrations.")
	}
	fmt.Fprintln(stdout, "Claude Code managed Bash hook (configured):", state.Claude.Mode)
	if state.Claude.Disabled {
		fmt.Fprintln(stdout, "Claude user settings disable hooks.")
	}
	if state.Claude.Manual {
		fmt.Fprintln(stdout, "Manual Claude hook detected; verify its mode in Claude Code.")
	}
	if state.Claude.DifferentBinary {
		fmt.Fprintln(stdout, "Claude hook is configured for another executable.")
	}
	fmt.Fprintln(stdout, "Network access during estimate: none")
	switch state.OpenCode {
	case "installed":
		fmt.Fprintln(stdout, "OpenCode plugin: installed · mode:", state.OpenCodeMode)
	case "upgrade":
		fmt.Fprintln(stdout, "OpenCode plugin: update available (tokendefrag opencode refresh)")
	case "absent":
		fmt.Fprintln(stdout, "OpenCode plugin: not installed (tokendefrag opencode install)")
	default:
		fmt.Fprintln(stdout, "OpenCode plugin: unknown; inspect the existing configuration")
	}
	if stats, err := shadow.ReadStats(filepath.Join(shadow.Home(), "stats", "ledger.jsonl"), time.Time{}); err == nil {
		requests := 0
		for _, agent := range stats.Agents {
			requests += agent.Requests
		}
		fmt.Fprintf(stdout, "Request and context observations: %d\n", requests)
		if h := stats.ClaudeHook; h != nil {
			fmt.Fprintf(stdout, "Claude Bash outputs observed: %d\n", h.Shadow.Outputs+h.Live.Outputs)
		}
	}
	if err != nil {
		fmt.Fprintln(stdout, "Claude Code transcripts: not found (use --root to select one)")
	} else {
		fmt.Fprintf(stdout, "Claude Code transcripts: readable (%s)\n", map[bool]string{true: "directory", false: "file"}[info.IsDir()])
	}
	if sessions, err := opencode.Discover(opencode.DefaultDB(), nil, ""); err != nil {
		fmt.Fprintln(stdout, "OpenCode database: not found")
	} else {
		fmt.Fprintf(stdout, "OpenCode database: readable (%d sessions)\n", len(sessions))
	}
	if sessions, err := codex.Discover(*codexHome, nil, ""); err != nil {
		fmt.Fprintln(stdout, "Codex sessions: not found")
	} else {
		fmt.Fprintf(stdout, "Codex sessions: readable (%d sessions)\n", len(sessions))
	}
	if sessions, err := pi.Discover(*piDir, nil, ""); err != nil {
		fmt.Fprintln(stdout, "Pi sessions: not found")
	} else {
		fmt.Fprintf(stdout, "Pi sessions: readable (%d sessions)\n", len(sessions))
	}
	if table, err := loadPrices(""); err == nil {
		fmt.Fprintf(stdout, "Pinned price table: embedded, %d models, dated %s\n", len(table.Models), table.AsOf)
	}
	return nil
}

func runPurge(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("purge", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	yes := flags.Bool("yes", false, "confirm deletion")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if !*yes {
		return fmt.Errorf("purge requires --yes; it only removes ~/.tokendefrag")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	target := filepath.Join(home, ".tokendefrag")
	if custom := os.Getenv("TOKENDEFRAG_HOME"); custom != "" {
		// An environment variable never chooses what gets deleted.
		fmt.Fprintln(stdout, "TOKENDEFRAG_HOME is set; remove that directory yourself if you want it gone.")
	}
	// The fixed literal target avoids following a user-supplied arbitrary path.
	if err := os.RemoveAll(target); err != nil {
		return fmt.Errorf("could not purge local TokenDefrag data")
	}
	fmt.Fprintln(stdout, "Removed ~/.tokendefrag if it existed. Agent transcripts were not touched.")
	return nil
}
