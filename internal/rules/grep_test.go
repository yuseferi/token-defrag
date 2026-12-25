package rules

import (
	"fmt"
	"strings"
	"testing"
)

func TestQualityGrepPaths(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 120; i++ {
		file := "handlers"
		if i%3 == 0 {
			file = "tests"
		}
		fmt.Fprintf(&b, "internal/payments/service/%s.go:%d:  lookup(accountID)\n", file, i)
	}
	cfg := DefaultConfig()
	cfg.Structured = "grep"
	out := checkQuality(t, qualityFixture("Grep", b.String()), cfg, GrepPaths)
	body, _, _ := strings.Cut(out, "\n[TokenDefrag: full output")
	if expandGrep(body) != b.String() {
		t.Fatal("match order, location or text changed")
	}
	for _, bad := range []string{"header\n", "x:0:no\n", "--\n", "x:3:\x1b[0m\n", "a.go-4-context\n", "\n"} {
		if _, ok := groupGrep(bad + b.String()); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
	for _, path := range []string{`C:\my folder\test.go`, `./a=b/c d.go`} {
		text := strings.TrimSuffix(strings.Repeat(path+":11: x=y:12: λ\n", 40), "\n")
		if got, ok := groupGrep(text); !ok || expandGrep(got) != text {
			t.Errorf("failed roundtrip: %s", path)
		}
	}
}

func TestQualityStructuredOptIn(t *testing.T) {
	m := qualityFixture("Grep", strings.Repeat("internal/payments/service/handler.go:18: abc\ninternal/payments/service/handler.go:24: def\n", 15))
	s := &Session{}
	t.Setenv("TOKENDEFRAG_STRUCTURED", "grep,json")
	if p := Apply(s, m, 10000, ConfigFromEnv()); len(p.Changes) != 1 || p.Changes[0].Rule != GrepPaths {
		t.Fatal("opt in failed")
	}
	t.Setenv("TOKENDEFRAG_STRUCTURED", "json")
	if p := Apply(s, m, 10000, ConfigFromEnv()); len(p.Applied) != 0 {
		t.Fatal("disabled rule replayed")
	}
	t.Setenv("TOKENDEFRAG_STRUCTURED", "1")
	m[1].Content[0]["name"] = "shell"
	if p := Apply(s, m, 10000, ConfigFromEnv()); len(p.Applied) != 0 {
		t.Fatal("changed tool replayed")
	}
}

func TestQualityRepeatedGroupedSearch(t *testing.T) {
	text := strings.Repeat("internal/payments/service/handler.go:18: abc\ninternal/payments/service/handler.go:24: def\n", 15)
	in := map[string]any{"pattern": "abc"}
	m := historyFixture("Grep", in, in, text)[:5]
	s := &Session{}
	cfg := DefaultConfig()
	cfg.Structured = "grep"
	Apply(s, m[:3], 10000, cfg)
	for range 2 {
		p := Apply(s, m, 10000, cfg)
		if len(p.Changes) != 2 || p.Changes[0].Rule != GrepPaths || p.Changes[1].Rule != DuplicateResult {
			t.Fatalf("expected one complete list and one reference: %+v", p.Changes)
		}
	}
}
