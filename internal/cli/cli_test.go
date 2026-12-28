package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/shadow"
)

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	got, err := parseSince("7d", now)
	if err != nil || !got.Equal(now.AddDate(0, 0, -7)) {
		t.Fatalf("%v %v", got, err)
	}
	if zero, err := parseSince("0d", now); err != nil || !zero.Equal(now) {
		t.Fatalf("zero duration should be the unfiltered sentinel: %v %v", zero, err)
	}
	if _, err := parseSince("yesterday", now); err == nil {
		t.Fatal("invalid duration accepted")
	}
}

func TestParseSinceRejectsEmptyAndOverflow(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	for _, value := range []string{"", "2562048h", "106752d", "999999999999999999999999h", "-1h"} {
		t.Run(value, func(t *testing.T) {
			_, err := parseSince(value, now)
			if err == nil || err.Error() != "--since must be YYYY-MM-DD, Nd, or Nh" {
				t.Fatalf("parseSince(%q) error = %v", value, err)
			}
		})
	}
	for _, value := range []string{"2562047h", "106751d"} {
		if _, err := parseSince(value, now); err != nil {
			t.Errorf("parseSince(%q): %v", value, err)
		}
	}
}

func TestCommandsRejectEmptySince(t *testing.T) {
	for _, command := range []string{"stats", "estimate"} {
		var stdout, stderr bytes.Buffer
		if code := Main([]string{command, "--since", ""}, &stdout, &stderr); code == 0 || !strings.Contains(stderr.String(), "--since must be YYYY-MM-DD, Nd, or Nh") {
			t.Fatalf("%s exit = %d, stderr = %q", command, code, stderr.String())
		}
	}
}

func TestEstimateFixtureNoContent(t *testing.T) {
	root, err := filepath.Abs("../../testdata/projects")
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Main([]string{"estimate", "--root", root, "--since", "0d", "--json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	for _, secret := range []string{"example-project", "synthetic-user-prompt", "private-api-key", "func Example"} {
		if strings.Contains(stdout.String(), secret) {
			t.Fatalf("output leaked %q", secret)
		}
	}
	if !strings.Contains(stdout.String(), `"cache_rewrite_overhead_usd"`) || !strings.Contains(stdout.String(), `"assumptions"`) {
		t.Fatal("missing report schema")
	}
}

func TestIndependentModeDiagnostics(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_DATA_HOME", "TOKENDEFRAG_HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME", "CODEX_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(name, home)
	}
	var out bytes.Buffer
	if Main([]string{"opencode", "install"}, &out, &out) != 0 {
		t.Fatal(out.String())
	}
	if err := shadow.SetOpenCodeMode(shadow.ModeLive); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"doctor", "stats"} {
		out.Reset()
		if Main([]string{command}, &out, &out) != 0 || !strings.Contains(out.String(), "mode: live") || strings.Contains(out.String(), "never rewritten") {
			t.Fatalf("%s: %s", command, out.String())
		}
	}
}

func TestLiveModeIsOffUntilEnabled(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	if mode := shadow.ReadMode(); mode != shadow.ModeShadow {
		t.Fatalf("a fresh install must start in shadow mode, got %q", mode)
	}
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"live", "on"}, &stdout, &stderr); code != 0 || shadow.ReadMode() != shadow.ModeLive {
		t.Fatalf("live on: %d %s", code, stderr.String())
	}
	if code := Main([]string{"shadow", "on"}, &stdout, &stderr); code != 0 || shadow.ReadMode() != shadow.ModeShadow {
		t.Fatalf("shadow on: %d", code)
	}
	if code := Main([]string{"shadow", "off"}, &stdout, &stderr); code != 0 || shadow.ReadMode() != shadow.ModeLive {
		t.Fatalf("shadow off means live: %d", code)
	}
	if code := Main([]string{"off"}, &stdout, &stderr); code != 0 || shadow.ReadMode() != shadow.ModeOff {
		t.Fatalf("off: %d", code)
	}
	if code := Main([]string{"live"}, &stdout, &stderr); code != 2 {
		t.Fatalf("a bare `live` must print usage, got %d", code)
	}
}

func TestEvalNeedsAVerb(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"eval"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "usage") {
		t.Fatalf("eval: %d %q", code, stderr.String())
	}
}

func TestEmbeddedPriceTableMatchesRepository(t *testing.T) {
	embedded, err := bundled.ReadFile("prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.ReadFile("../../prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(embedded, root) {
		t.Fatal("run `cp prices.yaml internal/cli/prices.yaml` after price updates")
	}
}
