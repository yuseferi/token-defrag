package service

import "testing"

func TestRetries(t *testing.T) {
	if Retries() != 4 {
		t.Fatalf("Retries() = %d, want 4: a request must be retried three times", Retries())
	}
}
