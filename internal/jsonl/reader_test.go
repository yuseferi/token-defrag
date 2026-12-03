package jsonl

import (
	"strings"
	"testing"
)

func TestOversizedLinesAreCountedAndReadingContinues(t *testing.T) {
	r := NewReader(strings.NewReader("12345\n"+strings.Repeat("x", 10000)+"\nend\n"+strings.Repeat("z", 10000)), 5)
	var lines []string
	var oversized []bool
	for r.Scan() {
		lines = append(lines, string(r.Bytes()))
		oversized = append(oversized, r.Oversized())
	}
	if r.Err() != nil || r.Skipped() != 2 || len(lines) != 4 || lines[0] != "12345" || lines[1] != "" || lines[2] != "end" || lines[3] != "" || !oversized[1] || !oversized[3] {
		t.Fatalf("lines %q oversized %v skipped %d err %v", lines, oversized, r.Skipped(), r.Err())
	}
}
