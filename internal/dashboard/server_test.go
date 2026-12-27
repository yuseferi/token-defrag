package dashboard

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/shadow"
)

func TestStorageRequiresExplicitAuthorizedCleanup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	const host = "127.0.0.1:38473"
	h := handler(host, "secret", "test")
	if err := os.Mkdir(filepath.Join(home, "stats"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "stats", "ledger.jsonl"), []byte("private text"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, body, token string
		code                      int
	}{
		{"GET", "/api/v1/overview", "", "", 401},
		{"GET", "/api/v1/storage", "", "", 401},
		{"GET", "/api/v1/storage", "", "secret", 200},
		{"POST", "/api/v1/storage/cleanup", `{"expiredOnly":true}`, "", 401},
		{"POST", "/api/v1/storage/cleanup", `{"expiredOnly":false}`, "secret", 400},
		{"POST", "/api/v1/storage/cleanup", `{"expiredOnly":true,"path":"other"}`, "secret", 400},
		{"POST", "/api/v1/storage/cleanup", `{"expiredOnly":true}`, "secret", 200},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Host = host
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code || strings.Contains(w.Body.String(), "private text") || strings.Contains(w.Body.String(), home) {
			t.Fatalf("%s %s: %d", tc.method, tc.path, w.Code)
		}
	}
}

func TestSessionBoundary(t *testing.T) {
	for _, k := range []string{"TOKENDEFRAG_HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME"} {
		t.Setenv(k, t.TempDir())
	}
	const host = "127.0.0.1:38473"
	const origin = "http://" + host
	const body = `{"target":"global","action":"pause","expected":{"mode":"shadow","claude":{"mode":"absent"},"opencode":"absent"}}`
	h := handler(host, "secret", "test")
	for _, tc := range []struct {
		host, origin, token, data string
		code                      int
	}{
		{"other", origin, "secret", body, 403}, {host, "", "secret", body, 403}, {host, "https://other", "secret", body, 403},
		{host, origin, "wrong", body, 401}, {host, origin, "secret", body + body, 400}, {host, origin, "secret", strings.Repeat(" ", 5000) + body, 400},
		{host, origin, "secret", body, 200}, {host, origin, "secret", body, 409},
	} {
		r := httptest.NewRequest("POST", "/api/v1/settings", strings.NewReader(tc.data))
		r.Host = tc.host
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Authorization", "Bearer "+tc.token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code || strings.Contains(w.Body.String(), "secret") || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d want %d", w.Code, tc.code)
		}
	}
	if shadow.ReadMode() != "off" {
		t.Fatal("pause did not persist")
	}
}
