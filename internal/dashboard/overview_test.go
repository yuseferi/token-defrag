package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func isolate(t *testing.T) string {
	t.Helper()
	for _, k := range []string{"HOME", "TOKENDEFRAG_HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME"} {
		t.Setenv(k, t.TempDir())
	}
	return os.Getenv("TOKENDEFRAG_HOME")
}

func TestOverviewLimitsActivityToTheRange(t *testing.T) {
	home := isolate(t)
	now := time.Now().UTC()
	var ledger strings.Builder
	for _, age := range []time.Duration{0, 3 * 24 * time.Hour, 10 * 24 * time.Hour, 45 * 24 * time.Hour, 200 * 24 * time.Hour} {
		fmt.Fprintf(&ledger, `{"v":1,"agent":"opencode","t":%q,"session":"private","live":true,"approx_tokens_saved":34}`+"\n", now.Add(-age).Format(time.RFC3339))
	}
	if err := os.Mkdir(filepath.Join(home, "stats"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "stats", "ledger.jsonl"), []byte(ledger.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	const host = "127.0.0.1:38473"
	h := handler(host, "secret", "test")
	for _, tc := range []struct {
		query                    string
		code, recent, comparable int
	}{
		{"?range=24h", 200, 1, 0},
		{"", 200, 2, 1},
		{"?range=7d", 200, 2, 1},
		{"?range=30d", 200, 3, 1},
		{"?range=all", 200, 5, 0},
		{"?range=year", 400, 0, 0},
	} {
		r := httptest.NewRequest("GET", "/api/v1/overview"+tc.query, nil)
		r.Host = host
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("%q: status %d", tc.query, w.Code)
		}
		if tc.code != 200 {
			continue
		}
		if strings.Contains(w.Body.String(), "private") {
			t.Fatalf("%q leaked a session ID", tc.query)
		}
		var got struct {
			Version  string
			Activity struct{ Recent, Buckets []json.RawMessage }
			Previous []json.RawMessage
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Version != "test" || len(got.Activity.Recent) != tc.recent || len(got.Activity.Buckets) != tc.recent || len(got.Previous) != tc.comparable {
			t.Errorf("%q: %d recent, %d buckets, %d previous; want %d, %d, %d", tc.query,
				len(got.Activity.Recent), len(got.Activity.Buckets), len(got.Previous), tc.recent, tc.recent, tc.comparable)
		}
	}
}

func TestSettingsRejectUnusableChanges(t *testing.T) {
	isolate(t)
	const host = "127.0.0.1:38473"
	h := handler(host, "secret", "test")
	for _, tc := range []struct {
		contentType, body string
		code              int
	}{
		{"text/plain", `{}`, 415},
		{"application/json", `{"unknown":true}`, 400},
		{"application/json", `{"target":"other","action":"pause","expected":{"mode":"shadow","claude":{"mode":"absent"},"opencode":"absent"}}`, 400},
	} {
		r := httptest.NewRequest("POST", "/api/v1/settings", strings.NewReader(tc.body))
		r.Host = host
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("Authorization", "Bearer secret")
		r.Header.Set("Content-Type", tc.contentType)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%s %s: got %d, want %d", tc.contentType, tc.body, w.Code, tc.code)
		}
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestRunServesThePrintedLinkUntilCancelled(t *testing.T) {
	isolate(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out lockedBuffer
	done := make(chan error, 1)
	go func() { done <- Run(ctx, 0, false, "test", &out) }()
	link := regexp.MustCompile(`(http://127\.0\.0\.1:\d+)/#(\S+)`)
	var match []string
	for deadline := time.Now().Add(5 * time.Second); match == nil; time.Sleep(5 * time.Millisecond) {
		if match = link.FindStringSubmatch(out.String()); match == nil && time.Now().After(deadline) {
			t.Fatalf("no link printed: %q", out.String())
		}
	}
	// Without keep-alive no spare connection can delay the shutdown below.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	for path, want := range map[string]int{"/": 200, "/api/v1/storage": 200} {
		r, err := http.NewRequest("GET", match[1]+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+match[2])
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != want {
			t.Errorf("%s: %d", path, response.StatusCode)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not stop")
	}
}
