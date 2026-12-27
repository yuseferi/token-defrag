package dashboard

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/shadow"
)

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
