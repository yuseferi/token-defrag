package synth

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestGenerateIsDeterministic(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	a, err := Generate(first, 7, Workloads()[:2])
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(second, 7, Workloads()[:2])
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != len(b) || len(a) == 0 {
		t.Fatalf("file counts differ: %d %d", len(a), len(b))
	}
	for i := range a {
		left, _ := os.ReadFile(a[i])
		right, _ := os.ReadFile(b[i])
		if !bytes.Equal(left, right) {
			t.Fatalf("%s is not reproducible", a[i])
		}
	}
	other := t.TempDir()
	c, _ := Generate(other, 8, Workloads()[:1])
	left, _ := os.ReadFile(a[0])
	right, _ := os.ReadFile(c[0])
	if bytes.Equal(left, right) {
		t.Fatal("seed has no effect")
	}
}

func TestStandardWorkloadsUnchanged(t *testing.T) {
	want := []Workload{
		{Name: "quick-fix", Description: "Short bug fix: a few reads, one edit, one test run", Sessions: 8, Prompts: 2, Steps: 4,
			Weights: map[string]int{stepRead: 4, stepEdit: 2, stepGrep: 2, stepTest: 1}, Files: 6, FileLines: 160, Model: "claude-sonnet-5-5"},
		{Name: "feature", Description: "Feature work: read, edit, re-read, test, repeat", Sessions: 4, Prompts: 8, Steps: 9,
			Weights: map[string]int{stepRead: 4, stepEdit: 3, stepReread: 2, stepGrep: 2, stepTest: 2}, Files: 14, FileLines: 260, Model: "claude-opus-5-5"},
		{Name: "debugging", Description: "Debugging with long, noisy build and test logs", Sessions: 3, Prompts: 10, Steps: 8,
			Weights: map[string]int{stepRead: 3, stepEdit: 1, stepGrep: 2, stepTest: 2, stepBuild: 3, stepReread: 1}, Files: 10, FileLines: 220, Model: "claude-opus-5-5"},
		{Name: "api-research", Description: "MCP and API tools returning pretty-printed JSON", Sessions: 3, Prompts: 10, Steps: 7,
			Weights: map[string]int{stepAPI: 5, stepRead: 2, stepGrep: 1, stepEdit: 1}, Files: 8, FileLines: 200, Model: "claude-opus-5-5"},
		{Name: "marathon", Description: "All-day refactor that grows far past 200k tokens", Sessions: 2, Prompts: 20, Steps: 12,
			Weights: map[string]int{stepRead: 4, stepEdit: 3, stepReread: 2, stepGrep: 2, stepTest: 2, stepBuild: 1}, Files: 40, FileLines: 340, ColdGapEvery: 9, Model: "claude-opus-5-5"},
	}
	if got := Workloads(); !reflect.DeepEqual(got, want) {
		t.Fatalf("standard workloads changed:\ngot  %#v\nwant %#v", got, want)
	}
	ExtendedWorkloads()[0].Weights[stepRead] = 999
	if !reflect.DeepEqual(Workloads(), want) || ExtendedWorkloads()[0].Weights[stepRead] == 999 {
		t.Fatal("workload calls must return independent data")
	}
}

func TestExtendedWorkloadsDeterministic(t *testing.T) {
	workloads := ExtendedWorkloads()
	if len(workloads) != 5 || !reflect.DeepEqual(workloads, ExtendedWorkloads()) {
		t.Fatal("extended workload definitions are not reproducible")
	}
	names := make(map[string]bool)
	for _, w := range Workloads() {
		names[w.Name] = true
	}
	for _, w := range workloads {
		if names[w.Name] {
			t.Fatalf("duplicate workload name %q", w.Name)
		}
		names[w.Name] = true
	}
	first, second := t.TempDir(), t.TempDir()
	a, err := Generate(first, 42, workloads)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(second, 42, ExtendedWorkloads())
	if err != nil {
		t.Fatal(err)
	}
	if len(a) == 0 || len(a) != len(b) {
		t.Fatalf("file counts differ: %d %d", len(a), len(b))
	}
	for i := range a {
		left, err := os.ReadFile(a[i])
		if err != nil {
			t.Fatal(err)
		}
		right, err := os.ReadFile(b[i])
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(a[i]) != filepath.Base(b[i]) || !bytes.Equal(left, right) {
			t.Fatalf("%s is not reproducible", a[i])
		}
	}
	other, err := Generate(t.TempDir(), 43, workloads[:1])
	if err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadFile(a[0])
	if err != nil {
		t.Fatal(err)
	}
	right, err := os.ReadFile(other[0])
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(left, right) {
		t.Fatal("seed has no effect on extended corpus")
	}
}

func TestClampOutputMirrorsShellCap(t *testing.T) {
	long := bytes.Repeat([]byte("synthetic line\n"), 5000)
	got := clampOutput(string(long))
	if len(got) > maxShellChars+100 || !bytes.Contains([]byte(got), []byte("lines truncated")) {
		t.Fatalf("not clamped: %d bytes", len(got))
	}
	if clampOutput("short") != "short" {
		t.Fatal("short output changed")
	}
}
