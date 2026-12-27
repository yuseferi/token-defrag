package shadow

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanupOnlyExpiredManagedFiles(t *testing.T) {
	home := t.TempDir()
	old := time.Now().Add(-31 * 24 * time.Hour)
	write := func(name string, expired bool) {
		p := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
		if expired {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	write("condensed/1234567812345678.txt", true)
	write("condensed/1234567812345679.txt", false)
	write("condensed/notes.txt", true)
	write("stats/ledger.jsonl", true)
	write("other/1234567812345678.jsonl", true)
	if err := os.Symlink("other", filepath.Join(home, "history")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("notes.txt", filepath.Join(home, "condensed/1234567812345670.txt")); err != nil {
		t.Fatal(err)
	}
	if got, err := ManagedStorage(home, 30*24*time.Hour, false); err != nil || got != (StorageInfo{Stats: 4, Recovery: 8, Expired: 1}) {
		t.Fatal(got, err)
	}
	if n := Retain(home, 30*24*time.Hour); n != 1 {
		t.Fatalf("automatic retention removed %d files, want one managed file", n)
	}
	write("condensed/1234567812345678.txt", true)
	if got, err := ManagedStorage(home, 30*24*time.Hour, true); err != nil || got != (StorageInfo{Stats: 4, Recovery: 4, Removed: 1}) {
		t.Fatal(got, err)
	}
	for _, name := range []string{"stats/ledger.jsonl", "condensed/notes.txt", "condensed/1234567812345670.txt", "condensed/1234567812345679.txt", "other/1234567812345678.jsonl"} {
		if _, err := os.Stat(filepath.Join(home, name)); err != nil {
			t.Fatal(err)
		}
	}
}
