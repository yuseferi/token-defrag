package cli

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestHelpVersionAndUsageErrors(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	for _, tc := range []struct {
		args           []string
		code           int
		stdout, stderr string
	}{
		{nil, 0, "Usage:", ""},
		{[]string{"--help"}, 0, "Usage:", ""},
		{[]string{"version"}, 0, Version, ""},
		{[]string{"nonsense"}, 2, "", `unknown command "nonsense"`},
		{[]string{"engine"}, 2, "", "engine --stdio"},
		{[]string{"claude", "install-hooks"}, 1, "", "the Bash hook was removed"},
		{[]string{"dashboard", "--help"}, 0, "", "no-open"},
		{[]string{"dashboard", "--unknown"}, 2, "", "not defined"},
		{[]string{"dashboard", "--port", "70000"}, 2, "", "usage: tokendefrag dashboard"},
		{[]string{"dashboard", "extra"}, 2, "", "usage: tokendefrag dashboard"},
		{[]string{"estimate", "extra"}, 1, "", "unexpected positional arguments"},
		{[]string{"estimate", "--since", "soon"}, 1, "", "--since must be"},
		{[]string{"estimate", "--prices", filepath.Join(t.TempDir(), "missing.yaml")}, 1, "", "tokendefrag:"},
	} {
		var stdout, stderr bytes.Buffer
		if code := Main(tc.args, &stdout, &stderr); code != tc.code || !strings.Contains(stdout.String(), tc.stdout) || !strings.Contains(stderr.String(), tc.stderr) {
			t.Errorf("%q: exit %d\nstdout: %s\nstderr: %s", tc.args, code, stdout.String(), stderr.String())
		}
	}
}

func TestDashboardReportsABusyPort(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var stdout, stderr bytes.Buffer
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	if code := Main([]string{"dashboard", "--no-open", "--port", port}, &stdout, &stderr); code != 1 || stderr.Len() == 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
}

func TestPurgeRemovesOnlyTheDefaultDirectory(t *testing.T) {
	home, custom := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TOKENDEFRAG_HOME", custom)
	data := filepath.Join(home, ".tokendefrag")
	transcripts := filepath.Join(home, ".claude", "projects")
	for _, dir := range []string{data, transcripts} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"purge"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "requires --yes") {
		t.Fatalf("unconfirmed purge: %d %s", code, stderr.String())
	}
	if _, err := os.Stat(data); err != nil {
		t.Fatal("an unconfirmed purge deleted data")
	}
	if code := Main([]string{"purge", "--yes"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "TOKENDEFRAG_HOME is set") {
		t.Fatalf("purge: %d %s%s", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatal("the default directory was not removed")
	}
	for _, dir := range []string{custom, transcripts} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("purge removed %s", dir)
		}
	}
}

func TestRealEvalNeedsKeyBudgetAndConfirmation(t *testing.T) {
	base := []string{"eval", "run", "--tasks", "../../eval/tasks", "--task", "quick-fix", "--out", filepath.Join(t.TempDir(), "out")}
	for _, tc := range []struct {
		key, want string
		extra     []string
	}{
		{"", "TOKENDEFRAG_EVAL_API_KEY", nil},
		{"sk-mock", "--budget is required", nil},
		{"sk-mock", "add --yes to confirm", []string{"--budget", "5"}},
	} {
		t.Setenv("TOKENDEFRAG_EVAL_API_KEY", tc.key)
		var stdout, stderr bytes.Buffer
		if code := Main(append(append([]string{}, base...), tc.extra...), &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), tc.want) {
			t.Errorf("%q %q: %d %s", tc.key, tc.extra, code, stderr.String())
		}
	}
}

func TestMockEvalWritesResultsThatReportCanRead(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"eval", "report", "--out", out}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "no results in") {
		t.Fatalf("report without results: %d %s", code, stderr.String())
	}
	if code := Main([]string{"eval", "run", "--mock", "--attempts", "1", "--tasks", "../../eval/tasks", "--task", "quick-fix", "--out", out}, &stdout, &stderr); code != 0 {
		t.Fatalf("mock eval: %d %s", code, stderr.String())
	}
	data, err := os.ReadFile(filepath.Join(out, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	var results struct {
		Agent string            `json:"agent"`
		Runs  []json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal(data, &results); err != nil || results.Agent != "scripted" || len(results.Runs) != 2 {
		t.Fatalf("results: %v %s", err, data)
	}
	written, err := os.ReadFile(filepath.Join(out, "REPORT.md"))
	if err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	if code := Main([]string{"eval", "report", "--out", out}, &stdout, &stderr); code != 0 || stdout.String() != string(written) {
		t.Fatalf("report differs from REPORT.md: %d %s", code, stderr.String())
	}
}

func TestNativeLauncherPassesAPrivatePluginAndRemovesIt(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	for _, k := range []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "ANTHROPIC_BASE_URL"} {
		t.Setenv(k, "")
	}
	record := filepath.Join(t.TempDir(), "record")
	t.Setenv("RECORD", record)
	script := filepath.Join(t.TempDir(), "claude")
	mock := `#!/bin/sh
[ -z "$ANTHROPIC_BASE_URL" ] || exit 9
[ "$2" = "--print" ] || exit 8
dir="${1#--plugin-dir=}"
[ -f "$dir/.claude-plugin/plugin.json" ] && [ -f "$dir/hooks/hooks.json" ] || exit 7
grep -q __TD_ "$dir/hooks/register.js" && exit 6
printf %s "$dir" > "$RECORD"
exit 3
`
	if err := os.WriteFile(script, []byte(mock), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOKENDEFRAG_CLAUDE", script)
	for _, tc := range []struct{ flag, mode string }{{"--shadow", "(shadow)"}, {"--live", "(live)"}} {
		var stderr bytes.Buffer
		if code := runClaude([]string{"--native", tc.flag, "--print"}, &stderr); code != 3 || !strings.Contains(stderr.String(), tc.mode) {
			t.Fatalf("%s: exit %d: %s", tc.flag, code, stderr.String())
		}
		dir, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(string(dir)); !os.IsNotExist(err) {
			t.Fatalf("plugin directory left behind: %s", dir)
		}
	}
}

func TestLauncherWithoutClaudeOrOnBedrock(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	t.Setenv("TOKENDEFRAG_CLAUDE", filepath.Join(t.TempDir(), "missing"))
	var stderr bytes.Buffer
	if code := runClaude(nil, &stderr); code != 127 || !strings.Contains(stderr.String(), "not found") {
		t.Fatalf("missing claude: %d %s", code, stderr.String())
	}
	script := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n[ -z \"$ANTHROPIC_BASE_URL\" ] && exit 0\nexit 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOKENDEFRAG_CLAUDE", script)
	t.Setenv("ANTHROPIC_BASE_URL", "")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1")
	if code := runClaude(nil, &stderr); code != 0 || !strings.Contains(stderr.String(), "starting Claude Code unchanged") {
		t.Fatalf("bedrock: %d %s", code, stderr.String())
	}
}
