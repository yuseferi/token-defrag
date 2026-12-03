package jsonl

import (
	"fmt"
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

func TestCRLFAtLimit(t *testing.T) {
	for _, limit := range []int{5, 4095, 4096} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			line := strings.Repeat("x", limit)
			r := NewReader(strings.NewReader(line+"\r\n"+line+"x\r\n"+line+"\nend\r\n"), limit)
			for i, want := range []string{line, "", line, "end"} {
				if !r.Scan() || string(r.Bytes()) != want || r.Oversized() != (i == 1) {
					t.Fatalf("record %d: got %q oversized %v err %v", i, r.Bytes(), r.Oversized(), r.Err())
				}
			}
			if r.Scan() || r.Err() != nil || r.Skipped() != 1 {
				t.Fatalf("skipped %d err %v", r.Skipped(), r.Err())
			}
		})
	}
}
