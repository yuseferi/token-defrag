package proxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/shadow"
)

func TestLiveAbortsTruncatedStream(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		chunk := "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":12}}}\n\n"
		_, _ = fmt.Fprintf(rw, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n", len(chunk), chunk)
		_ = rw.Flush() // No terminating chunk: the stream failed after usage arrived.
	}))
	defer api.Close()
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	metered := make(chan *pricing.Usage, 1)
	server, err := Start(Options{Upstream: api.URL, Engine: shadow.NewLive(testPrices(t), rules.DefaultConfig()), Live: true,
		Meter: func(_ []byte, usage *pricing.Usage) { metered <- usage }})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	response := post(t, server.URL, liveBody(t), nil)
	data, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr == nil || !strings.Contains(string(data), "input_tokens") {
		t.Fatalf("expected partial response and stream error, got %q, %v", data, readErr)
	}
	if usage := <-metered; usage != nil {
		t.Fatalf("partial usage was metered as complete: %+v", usage)
	}
	_ = server.Close()
	ledger, err := os.ReadFile(filepath.Join(home, "stats", "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var record shadow.Record
	if err := json.Unmarshal(ledger, &record); err != nil || record.Usage != nil || record.Error != "upstream_stream" {
		t.Fatalf("want an upstream_stream error without usage, got %s (%v)", ledger, err)
	}
}

func TestLiveAndShadowJoinEncodedPathsAndQueries(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	for _, tc := range []struct {
		name, base, incoming, want string
	}{
		{"both", "/root%2Fsegment/?base=%2F", "/pre%2Ffix/v1/messages?beta=1&beta=2", "/root%2Fsegment/pre%2Ffix/v1/messages?base=%2F&beta=1&beta=2"},
		{"base-only", "/root?base=1", "/v1/messages", "/root/v1/messages?base=1"},
		{"request-only", "/root/", "/v1/messages?beta=1", "/root/v1/messages?beta=1"},
		{"invalid-query", "/root?base=1", "/v1/messages?bad=a;b&valid=%2f", "/root/v1/messages?base=1&valid=%2F"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{shadow.ModeShadow, shadow.ModeLive} {
				server, _ := startMode(t, api.URL+tc.base, func() string { return mode })
				response, err := http.Post(server.URL+tc.incoming, "application/json", strings.NewReader(requestBody))
				if err != nil {
					t.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, response.Body)
				response.Body.Close()
				if got := (<-requests).path; got != tc.want {
					t.Errorf("%s: got %q, want %q", mode, got, tc.want)
				}
			}
		})
	}
}

func TestLiveFallbackOnlyForInvalidRequests(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		wantRetry bool
	}{
		{"invalid-400", 400, `{"type":"error","error":{"type":"invalid_request_error"}}`, true},
		{"invalid-422", 422, `{"type":"error","error":{"type":"invalid_request_error"}}`, true},
		{"too-large", 413, `{"type":"error","error":{"type":"invalid_request_error"}}`, false},
		{"other-400", 400, `{"type":"error","error":{"type":"authentication_error"}}`, false},
		{"other-422", 422, `{"type":"error","error":{"type":"rate_limit_error"}}`, false},
		{"wrong-envelope", 400, `{"type":"message","error":{"type":"invalid_request_error"}}`, false},
		{"malformed", 400, `not json`, true},
		{"large-body", 400, strings.Repeat("x", maxRejectionBody+1024), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			requests := make(chan string, 2)
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				requests <- string(body)
				if calls.Add(1) == 1 {
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
					return
				}
				_, _ = io.WriteString(w, "retried")
			}))
			defer api.Close()
			server, _ := startLive(t, api.URL)
			original := liveBody(t)
			response := post(t, server.URL, original, nil)
			body, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			first := <-requests
			if !strings.Contains(first, "TokenDefrag:") {
				t.Fatal("first request was not rewritten")
			}
			if tc.wantRetry {
				if calls.Load() != 2 || response.StatusCode != 200 || string(body) != "retried" || <-requests != original {
					t.Fatalf("expected fallback: calls=%d status=%d body=%q", calls.Load(), response.StatusCode, body)
				}
			} else if calls.Load() != 1 || response.StatusCode != tc.status || string(body) != tc.body {
				t.Fatalf("expected unchanged error: calls=%d status=%d body length=%d", calls.Load(), response.StatusCode, len(body))
			}
		})
	}
}

func TestLiveRemovesConnectionNominatedHeaders(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) {
		w.Header().Add("Connection", "X-Upstream-Hop, X-Another-Hop")
		w.Header().Add("Connection", "X-Third-Hop")
		w.Header().Set("X-Upstream-Hop", "secret")
		w.Header().Set("X-Another-Hop", "secret")
		w.Header().Set("X-Third-Hop", "secret")
		w.Header().Set("X-End-To-End", "kept")
	})
	server, _ := startLive(t, api.URL)
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/messages", strings.NewReader(requestBody))
	request.Header.Add("Connection", "X-Request-Hop, x-another-hop")
	request.Header.Add("Connection", "X-Third-Hop")
	request.Header.Set("X-Request-Hop", "secret")
	request.Header.Set("X-Another-Hop", "secret")
	request.Header.Set("X-Third-Hop", "secret")
	request.Header.Set("X-End-To-End", "kept")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	got := <-requests
	for _, key := range []string{"Connection", "X-Request-Hop", "X-Another-Hop", "X-Third-Hop"} {
		if got.headers.Get(key) != "" {
			t.Errorf("request forwarded %s", key)
		}
	}
	for _, key := range []string{"Connection", "X-Upstream-Hop", "X-Another-Hop", "X-Third-Hop"} {
		if response.Header.Get(key) != "" {
			t.Errorf("response forwarded %s", key)
		}
	}
	if got.headers.Get("X-End-To-End") != "kept" || response.Header.Get("X-End-To-End") != "kept" {
		t.Fatal("end-to-end header was lost")
	}
}
