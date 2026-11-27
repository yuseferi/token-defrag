package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestLiveModeCannotBeEnabled(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	for _, args := range [][]string{{"shadow", "off"}, {"shadow"}, {"eval"}} {
		var stdout, stderr bytes.Buffer
		if code := Main(args, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "no proxy or live mode") {
			t.Fatalf("%v: exit %d, %q", args, code, stderr.String())
		}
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
