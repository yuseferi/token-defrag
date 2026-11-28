package calc

import "testing"

func TestSum(t *testing.T) {
	if got := Sum(1, 2, 3); got != 6 {
		t.Fatalf("Sum(1, 2, 3) = %d, want 6", got)
	}
}

func TestMean(t *testing.T) {
	if got := Mean(2, 4); got != 3 {
		t.Fatalf("Mean(2, 4) = %v, want 3", got)
	}
}
