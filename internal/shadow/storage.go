package shadow

import (
	"os"
	"path/filepath"
	"regexp"
	"time"
)

type StorageInfo struct {
	Recovery int64 `json:"recovery"`
	Stats    int64 `json:"stats"`
	Expired  int   `json:"expired"`
	Removed  int   `json:"removed"`
}

var recoveryName = regexp.MustCompile(`^(condensed/[a-f0-9]{16}\.txt|history/[a-f0-9]{16}\.jsonl|state/[a-f0-9]{32}\.json)$`)

// ManagedStorage reports sizes and optionally expires managed files. Leave unrelated
// files, nested directories and links alone even with a custom data home.
func ManagedStorage(home string, maxAge time.Duration, clean bool) (StorageInfo, error) {
	var s StorageInfo
	root, err := os.OpenRoot(home)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	defer root.Close()
	cutoff := time.Now().Add(-maxAge)
	for _, dir := range []string{"condensed", "history", "state", "stats"} {
		info, err := root.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return s, err
		}
		if !info.IsDir() {
			continue
		}
		f, err := root.Open(dir)
		if err != nil {
			return s, err
		}
		entries, err := f.ReadDir(-1)
		f.Close()
		if err != nil {
			return s, err
		}
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			if !recoveryName.MatchString(filepath.ToSlash(path)) && path != "stats/ledger.jsonl" && path != "stats/claude-hook.jsonl" {
				continue
			}
			info, err := root.Lstat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return s, err
			}
			if !info.Mode().IsRegular() {
				continue
			}
			if dir == "stats" {
				s.Stats += info.Size()
				continue
			}
			if info.ModTime().Before(cutoff) {
				if clean {
					if err := root.Remove(path); err != nil {
						return s, err
					}
					s.Removed++
					continue
				}
				s.Expired++
			}
			s.Recovery += info.Size()
		}
	}
	return s, nil
}
