package synth

import (
	"bytes"
	"os"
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
