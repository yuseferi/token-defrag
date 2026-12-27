package dashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/yuseferi/token-defrag/internal/shadow"
)

type storageInfo struct {
	Recovery int64 `json:"recovery"`
	Stats    int64 `json:"stats"`
	Expired  int   `json:"expired"`
	Removed  int   `json:"removed"`
}

var recoveryName = regexp.MustCompile(`^(condensed/[a-f0-9]{16}\.txt|history/[a-f0-9]{16}\.jsonl|state/[a-f0-9]{32}\.json)$`)

// Never accept a path or retention period from a browser. Leave unrelated
// files, nested directories and links alone even with a custom data home.
func storage(home string, clean bool) (storageInfo, error) {
	var s storageInfo
	root, err := os.OpenRoot(home)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	defer root.Close()
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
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

func storageHandler(w http.ResponseWriter, r *http.Request) {
	clean := r.Method == http.MethodPost
	if clean {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64))
		if err != nil || r.Header.Get("Content-Type") != "application/json" || string(body) != `{"expiredOnly":true}` {
			http.Error(w, "confirmation required", 400)
			return
		}
	}
	info, err := storage(shadow.Home(), clean)
	if err != nil {
		http.Error(w, "cannot inspect storage", 500)
		return
	}
	_ = json.NewEncoder(w).Encode(info)
}
