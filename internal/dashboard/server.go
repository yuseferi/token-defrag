// Package dashboard serves the embedded, local-only TokenDefrag UI.
package dashboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"time"

	"github.com/yuseferi/token-defrag/internal/integrations"
	"github.com/yuseferi/token-defrag/internal/shadow"
)

//go:embed assets
var assets embed.FS

func Run(ctx context.Context, port int, open bool, version string, out io.Writer) error {
	l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return err
	}
	defer l.Close()
	host := l.Addr().String()
	var key [32]byte
	if _, err = rand.Read(key[:]); err != nil {
		return err
	}
	secret := base64.RawURLEncoding.EncodeToString(key[:])
	url := "http://" + host + "/#" + secret
	server := &http.Server{Handler: handler(host, secret, version), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan error, 1)
	go func() { done <- server.Serve(l) }()
	if open {
		opener := "xdg-open"
		if runtime.GOOS == "darwin" {
			opener = "open"
		}
		if err := exec.CommandContext(ctx, opener, url).Run(); err != nil {
			open = false
		}
	}
	if !open {
		fmt.Fprintln(out, "Private dashboard link (do not share):", url)
	}
	fmt.Fprintln(out, "TokenDefrag dashboard on", host, "· Ctrl+C to stop")
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		timeout, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err := server.Shutdown(timeout)
		if errors.Is(err, context.DeadlineExceeded) {
			// Shutdown waits for connections that never sent a request, which
			// browsers open in advance. Close whatever is left.
			return server.Close()
		}
		return err
	}
}

func handler(host, secret, version string) http.Handler {
	var index shadow.ActivityIndex
	root, _ := fs.Sub(assets, "assets")
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(root))
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/overview", func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().UTC()
		today := now.Truncate(24 * time.Hour)
		var since time.Time
		switch r.URL.Query().Get("range") {
		case "today":
			since = today
		case "24h":
			since = now.Truncate(time.Hour).Add(-23 * time.Hour)
		case "7d", "":
			since = today.AddDate(0, 0, -6)
		case "30d":
			since = today.AddDate(0, 0, -29)
		case "all":
		default:
			http.Error(w, "invalid range", 400)
			return
		}
		// Use one snapshot so comparisons and the current view observe the
		// same ledger. Compare only complete UTC hours in both windows.
		var prior time.Time
		if !since.IsZero() {
			span := map[string]int{"today": 1, "24h": 1, "7d": 7, "": 7, "30d": 30}[r.URL.Query().Get("range")]
			prior = since.AddDate(0, 0, -span)
		}
		activity, err := index.Snapshot(shadow.Home(), prior)
		if err != nil {
			http.Error(w, "unable to read activity", 500)
			return
		}
		var previous []shadow.ActivityBucket
		if !since.IsZero() {
			cutoff := prior.Add(now.Truncate(time.Hour).Sub(since))
			for len(activity.Buckets) > 0 && activity.Buckets[0].Start.Before(since) {
				b := activity.Buckets[0]
				activity.Buckets = activity.Buckets[1:]
				if b.Start.Before(cutoff) {
					previous = append(previous, b)
				}
			}
			for n := len(activity.Recent); n > 0 && activity.Recent[n-1].Time.Before(since); n-- {
				activity.Recent = activity.Recent[:n-1]
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"activity": activity, "previous": previous, "config": integrations.Inspect(), "version": version, "since": since, "now": now})
	})
	api.HandleFunc("GET /api/v1/storage", storageHandler)
	api.HandleFunc("POST /api/v1/storage/cleanup", storageHandler)
	api.HandleFunc("POST /api/v1/settings", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "JSON required", 415)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		var change integrations.Change
		if err != nil || !jsontext.Value(body).IsValid() {
			http.Error(w, "invalid input", 400)
			return
		}
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if dec.Decode(&change) != nil {
			http.Error(w, "invalid change", 400)
			return
		}
		if err := integrations.Apply(change); err != nil {
			if errors.Is(err, integrations.ErrConflict) {
				http.Error(w, "settings changed; refresh and retry", 409)
				return
			}
			http.Error(w, "change failed; check configuration and permissions", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(integrations.Inspect())
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+secret)) != 1 {
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		api.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'none'")
		origin := r.Header.Get("Origin")
		if r.Host != host || (origin != "" || r.Method == "POST") && origin != "http://"+host {
			http.Error(w, "forbidden", 403)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
