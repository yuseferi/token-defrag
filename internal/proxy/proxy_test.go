package proxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/shadow"
)

const requestBody = `{"model":"claude-test","max_tokens":10,"stream":true,"metadata":{"user_id":"user_x_account_y_session_abc"},"messages":[{"role":"user","content":"synthetic prompt"}]}`

const sseResponse = "event: message_start\n" +
	`data: {"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":12,"cache_creation_input_tokens":3000,"cache_read_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":3000},"output_tokens":1}}}` + "\n\n" +
	"event: content_block_delta\n" +
	`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"synthetic answer"}}` + "\n\n" +
	"event: message_delta\n" +
	`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":42}}` + "\n\n" +
	"event: message_stop\n" + `data: {"type":"message_stop"}` + "\n\n"

func testPrices(t *testing.T) *pricing.Table {
	t.Helper()
	table, err := pricing.Load(strings.NewReader(`version: 1
provider: anthropic
as_of: "2026-11-26"
currency: USD
cache_write: {five_minute_multiplier: 1.25, one_hour_multiplier: 2.0}
models:
  claude-test: {input: 3, output: 15, cache_read: 0.30}
`))
	if err != nil {
		t.Fatal(err)
	}
	return table
}

type seen struct {
	body    []byte
	headers http.Header
	path    string
}

func upstream(t *testing.T, respond func(w http.ResponseWriter)) (*httptest.Server, chan seen) {
	t.Helper()
	requests := make(chan seen, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- seen{body: body, headers: r.Header.Clone(), path: r.URL.RequestURI()}
		respond(w)
	}))
	t.Cleanup(server.Close)
	return server, requests
}

func start(t *testing.T, upstreamURL string, mode func() string) (*Server, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	engine := shadow.New(testPrices(t), rules.DefaultConfig())
	server, err := Start(Options{Upstream: upstreamURL, Engine: engine, Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server, filepath.Join(home, "stats", "ledger.jsonl")
}

func post(t *testing.T, url, body string, headers map[string]string) *http.Response {
	t.Helper()
	request, _ := http.NewRequest(http.MethodPost, url+"/v1/messages?beta=true", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func TestForwardsRequestAndStreamUnchangedAndRecordsUsage(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, sseResponse)
	})
	server, ledger := start(t, api.URL, nil)
	response := post(t, server.URL, requestBody, map[string]string{"x-api-key": "sk-synthetic-secret", "Authorization": "Bearer synthetic-token", "anthropic-beta": "x"})
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if string(body) != sseResponse {
		t.Fatal("response stream changed")
	}
	got := <-requests
	if string(got.body) != requestBody || got.path != "/v1/messages?beta=true" {
		t.Fatalf("request changed: %s %s", got.path, got.body)
	}
	if got.headers.Get("x-api-key") != "sk-synthetic-secret" || got.headers.Get("Authorization") != "Bearer synthetic-token" || got.headers.Get("anthropic-beta") != "x" {
		t.Fatal("headers were not forwarded unchanged")
	}
	_ = server.Close()
	data, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal("no ledger record")
	}
	for _, secret := range []string{"sk-synthetic-secret", "synthetic-token", "synthetic prompt", "synthetic answer"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatalf("ledger leaked %q", secret)
		}
	}
	var record shadow.Record
	if json.Unmarshal(bytes.TrimSpace(data), &record) != nil || record.Usage == nil {
		t.Fatalf("bad record: %s", data)
	}
	if record.Usage.Input != 12 || record.Usage.Cache1h != 3000 || record.Usage.Output != 42 || !record.Priced || record.Agent != "claude" {
		t.Fatalf("usage not captured: %#v", record.Usage)
	}
}

func TestStreamIsFlushedIncrementally(t *testing.T) {
	release := make(chan struct{})
	api, _ := upstream(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: ping\ndata: {}\n\n")
		w.(http.Flusher).Flush()
		<-release
	})
	server, _ := start(t, api.URL, nil)
	response := post(t, server.URL, requestBody, nil)
	defer response.Body.Close()
	line := make(chan string, 1)
	go func() {
		text, _ := bufio.NewReader(response.Body).ReadString('\n')
		line <- text
	}()
	select {
	case text := <-line:
		if text != "event: ping\n" {
			t.Fatalf("got %q", text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first event was buffered")
	}
	close(release)
}

func TestDeltaTotalKeepsCacheWriteLifetime(t *testing.T) {
	total := int64(3000)
	start := wireUsage{CacheCreation: &total}
	start.Split = &struct {
		FiveMinute int64 `json:"ephemeral_5m_input_tokens"`
		OneHour    int64 `json:"ephemeral_1h_input_tokens"`
	}{OneHour: 3000}
	var s usageScanner
	s.apply(start)
	s.apply(wireUsage{CacheCreation: &total})
	if s.value.Cache1h != 3000 || s.value.Cache5m != 0 {
		t.Fatalf("one-hour cache write lost: %+v", s.value)
	}
}

func TestGzipJSONUsageIsCaptured(t *testing.T) {
	api, _ := upstream(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		zipped := gzip.NewWriter(w)
		_, _ = io.WriteString(zipped, `{"id":"msg","usage":{"input_tokens":5,"cache_read_input_tokens":7,"output_tokens":9}}`)
		_ = zipped.Close()
	})
	server, ledger := start(t, api.URL, nil)
	response := post(t, server.URL, strings.Replace(requestBody, `"stream":true`, `"stream":false`, 1), map[string]string{"Accept-Encoding": "gzip"})
	_, _ = io.ReadAll(response.Body)
	response.Body.Close()
	_ = server.Close()
	data, _ := os.ReadFile(ledger)
	var record shadow.Record
	if json.Unmarshal(bytes.TrimSpace(data), &record) != nil || record.Usage == nil || record.Usage.CacheRead != 7 || record.Usage.Output != 9 {
		t.Fatalf("gzip usage not captured: %s", data)
	}
}

func TestRejectsForeignHostsAndBrowsers(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	server, _ := start(t, api.URL, nil)
	response := post(t, server.URL, requestBody, map[string]string{"Origin": "https://evil.example"})
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("browser request allowed: %d", response.StatusCode)
	}
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/messages", strings.NewReader(requestBody))
	request.Host = "attacker.example"
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign host allowed: %d", response.StatusCode)
	}
	select {
	case <-requests:
		t.Fatal("rejected request reached the upstream")
	default:
	}
}

func TestOffModeAndOtherEndpointsPassThroughWithoutRecords(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"input_tokens":5}`)
	})
	mode := shadow.ModeOff
	server, ledger := start(t, api.URL, func() string { return mode })
	response := post(t, server.URL, requestBody, nil)
	response.Body.Close()
	<-requests
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/messages/count_tokens", strings.NewReader(requestBody))
	mode = shadow.ModeShadow
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if got := <-requests; got.path != "/v1/messages/count_tokens" || string(got.body) != requestBody {
		t.Fatal("count_tokens not forwarded unchanged")
	}
	_ = server.Close()
	if _, err := os.Stat(ledger); !os.IsNotExist(err) {
		t.Fatal("off mode or count_tokens wrote a record")
	}
}

func TestMalformedBodyStillForwards(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadRequest) })
	server, _ := start(t, api.URL, nil)
	response := post(t, server.URL, `{not json`, nil)
	response.Body.Close()
	if got := <-requests; string(got.body) != `{not json` || response.StatusCode != http.StatusBadRequest {
		t.Fatal("malformed request must pass through untouched")
	}
}

func TestUpstreamFailureIsBadGateway(t *testing.T) {
	api := httptest.NewServer(http.NotFoundHandler())
	api.Close()
	server, _ := start(t, api.URL, nil)
	response := post(t, server.URL, requestBody, nil)
	response.Body.Close()
	if response.StatusCode != http.StatusBadGateway {
		t.Fatalf("got %d", response.StatusCode)
	}
}

func TestSessionHint(t *testing.T) {
	if sessionHint("user_abc_account_def_session_1234-uuid") != "1234-uuid" || sessionHint("plain") != "" {
		t.Fatal("session hint")
	}
}

func TestOversizedBodyIsForwardedWhole(t *testing.T) {
	previous := maxShadowBody
	maxShadowBody = 16
	t.Cleanup(func() { maxShadowBody = previous })
	api, requests := upstream(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	server, ledger := start(t, api.URL, nil)
	response := post(t, server.URL, requestBody, nil)
	response.Body.Close()
	if got := <-requests; string(got.body) != requestBody {
		t.Fatalf("oversized body truncated: %d of %d bytes", len(got.body), len(requestBody))
	}
	_ = server.Close()
	if _, err := os.Stat(ledger); !os.IsNotExist(err) {
		t.Fatal("oversized request should not be measured")
	}
}

func TestClientForwardedForHeaderPassesThrough(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	server, _ := start(t, api.URL, nil)
	response := post(t, server.URL, requestBody, map[string]string{"X-Custom-Gateway": "team-a"})
	response.Body.Close()
	if got := <-requests; got.headers.Get("X-Custom-Gateway") != "team-a" {
		t.Fatal("custom header dropped")
	}
}

func liveBody(t *testing.T) string {
	t.Helper()
	var output strings.Builder
	for i := 0; i < 3000; i++ {
		output.WriteString("synthetic build line " + strings.Repeat("x", 20) + " " + string(rune('a'+i%26)) + "\n")
	}
	request := map[string]any{"model": "claude-test", "max_tokens": 10, "system": "synthetic system",
		"messages": []any{
			map[string]any{"role": "user", "content": "build it"},
			map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "make"}}}},
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": output.String()}}},
		}}
	data, _ := json.Marshal(request)
	return string(data)
}

func startLive(t *testing.T, upstreamURL string) (*Server, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	engine := shadow.NewLive(testPrices(t), rules.DefaultConfig())
	server, err := Start(Options{Upstream: upstreamURL, Engine: engine, Live: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server, home
}

func TestLiveSendsCondensedRequestAndStoresOriginal(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"usage":{"input_tokens":3,"cache_creation_input_tokens":500,"output_tokens":4}}`)
	})
	server, home := startLive(t, api.URL)
	body := liveBody(t)
	response := post(t, server.URL, body, map[string]string{"x-api-key": "sk-live"})
	_, _ = io.ReadAll(response.Body)
	response.Body.Close()
	got := <-requests
	if len(got.body) >= len(body) || !strings.Contains(string(got.body), "TokenDefrag: kept head, tail") {
		t.Fatalf("request was not condensed: %d >= %d", len(got.body), len(body))
	}
	if !strings.Contains(string(got.body), `"system":"synthetic system"`) || got.headers.Get("x-api-key") != "sk-live" {
		t.Fatal("other fields or headers changed")
	}
	matches, _ := filepath.Glob(filepath.Join(home, "condensed", "*.txt"))
	if len(matches) != 1 {
		t.Fatalf("expected one stored original, got %v", matches)
	}
	if !strings.Contains(string(got.body), home+"/condensed/") {
		t.Fatal("stub does not point at the stored original")
	}
	_ = server.Close()
	data, _ := os.ReadFile(filepath.Join(home, "stats", "ledger.jsonl"))
	if !strings.Contains(string(data), `"live":true`) {
		t.Fatalf("ledger did not record a live request: %s", data)
	}
}

func TestLiveShortensToolResultBeforeTrailingSystemMessages(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	server, home := startLive(t, api.URL)
	base := []byte(liveBody(t))
	var req wireRequest
	if err := json.Unmarshal(base, &req); err != nil {
		t.Fatal(err)
	}
	note := json.RawMessage(`{ "role": "system", "content": "synthetic turn reminder", "clear_at": "next_user_message" }`)
	effort := json.RawMessage(`{ "role": "system", "content": [], "output_config": { "effort": "low" } }`)
	messages, err := json.Marshal(append(req.Messages, note, effort))
	if err != nil {
		t.Fatal(err)
	}
	body, err := replaceField(base, "messages", messages)
	if err != nil {
		t.Fatal(err)
	}
	// Capture the actual input bytes; json.Marshal compacts the raw messages.
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	response := post(t, server.URL, string(body), nil)
	response.Body.Close()
	got := <-requests
	if len(got.body) >= len(body) || !bytes.Contains(got.body, []byte("TokenDefrag: kept head, tail")) {
		_ = server.Close()
		ledger, _ := os.ReadFile(filepath.Join(home, "stats", "ledger.jsonl"))
		t.Fatalf("trailing system messages hid an eligible fresh result: %s", ledger)
	}
	var rewritten wireRequest
	if err := json.Unmarshal(got.body, &rewritten); err != nil {
		t.Fatal(err)
	}
	if len(rewritten.Messages) != len(req.Messages) {
		t.Fatal("rewrite changed the message count")
	}
	for i := len(req.Messages) - 2; i < len(req.Messages); i++ {
		if !bytes.Equal(rewritten.Messages[i], req.Messages[i]) {
			t.Fatal("system message did not retain its bytes and position")
		}
	}
}

func TestLiveFallsBackToOriginalWhenRejected(t *testing.T) {
	var bodies []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(data))
		if strings.Contains(string(data), "TokenDefrag:") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"synthetic rejection"}`)
			return
		}
		_, _ = io.WriteString(w, `{"usage":{"input_tokens":3,"output_tokens":4}}`)
	}))
	defer api.Close()
	server, home := startLive(t, api.URL)
	body := liveBody(t)
	response := post(t, server.URL, body, nil)
	_, _ = io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || len(bodies) != 2 || bodies[1] != body {
		t.Fatalf("expected a rejected rewrite then the original: status %d, %d requests", response.StatusCode, len(bodies))
	}
	_ = server.Close()
	data, _ := os.ReadFile(filepath.Join(home, "stats", "ledger.jsonl"))
	if !strings.Contains(string(data), `"fallback":true`) {
		t.Fatalf("fallback not recorded: %s", data)
	}
}

func TestLiveValidationForwardsOriginalAndRecordsReasonCodes(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	server, home := startLive(t, api.URL)
	// The large result is eligible for trimming, but a pre-existing empty
	// message is invalid under the local validator, even on the original.
	base := liveBody(t)
	body := strings.Replace(base, `"content":"build it","role":"user"},`,
		`"content":"build it","role":"user"},{"role":"assistant","content":[]},`, 1)
	if body == base {
		t.Fatal("fixture did not insert an empty message")
	}
	response := post(t, server.URL, body, nil)
	_, _ = io.ReadAll(response.Body)
	response.Body.Close()
	if got := <-requests; string(got.body) != body {
		t.Fatal("validation failure did not forward the original bytes")
	}
	_ = server.Close()
	data, err := os.ReadFile(filepath.Join(home, "stats", "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var record shadow.Record
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	want := shadow.ValidationDiagnostic{Original: "empty_message", Proposed: "empty_message"}
	if record.Error != "invalid_rewrite" || record.Live || record.Fallback || record.Validation == nil || *record.Validation != want {
		t.Fatalf("unexpected validation record: %s", data)
	}
	if bytes.Contains(data, []byte("synthetic")) {
		t.Fatal("validation diagnostics must not contain request content")
	}
}

func TestProxyAddsNoCompressionOfItsOwn(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"ok":true}`) })
	server, _ := start(t, api.URL, nil)
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/messages", strings.NewReader(requestBody))
	request.Header.Set("Accept-Encoding", "identity")
	response, err := (&http.Client{Transport: &http.Transport{DisableCompression: true}}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if got := (<-requests).headers.Get("Accept-Encoding"); got != "identity" {
		t.Fatalf("upstream saw Accept-Encoding %q, want the client's own", got)
	}
}

func TestLiveDoesNotFollowRedirects(t *testing.T) {
	var elsewhere bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere = r.Header.Get("x-api-key") != ""
	}))
	defer other.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/messages", http.StatusTemporaryRedirect)
	}))
	defer api.Close()
	server, _ := startLive(t, api.URL)
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/messages", strings.NewReader(liveBody(t)))
	request.Header.Set("x-api-key", "sk-live")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if elsewhere || response.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("redirect followed with credentials: status %d, elsewhere=%v", response.StatusCode, elsewhere)
	}
}

func startMode(t *testing.T, upstreamURL string, mode func() string) (*Server, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	server, err := Start(Options{Upstream: upstreamURL, Engine: shadow.NewLive(testPrices(t), rules.DefaultConfig()), Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server, home
}

func TestModeFileDecidesWhetherRequestsAreCondensed(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) {
		_, _ = io.WriteString(w, `{"usage":{"input_tokens":3,"output_tokens":4}}`)
	})
	var mode atomic.Value
	mode.Store(shadow.ModeShadow)
	server, _ := startMode(t, api.URL, func() string { return mode.Load().(string) })
	body := liveBody(t)
	for _, want := range []struct {
		mode      string
		condensed bool
	}{{shadow.ModeShadow, false}, {shadow.ModeLive, true}, {shadow.ModeOff, false}} {
		mode.Store(want.mode)
		response := post(t, server.URL, body, nil)
		_, _ = io.ReadAll(response.Body)
		response.Body.Close()
		got := <-requests
		if condensed := string(got.body) != body; condensed != want.condensed {
			t.Fatalf("mode %s: condensed=%v, want %v", want.mode, condensed, want.condensed)
		}
	}
}

func TestLiveKeepsUneditedMessagesByteForByte(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) {
		_, _ = io.WriteString(w, `{"usage":{"input_tokens":3,"output_tokens":4}}`)
	})
	server, _ := startMode(t, api.URL, func() string { return shadow.ModeLive })
	var output strings.Builder
	for i := 0; i < 3000; i++ {
		output.WriteString("synthetic build line " + strings.Repeat("x", 20) + "\n")
	}
	outputJSON, _ := json.Marshal(output.String())
	// Odd spelling that a decode and re-encode would normalise.
	body := `{"model":"claude-test","max_tokens":10,"stream":false,"system":[{"type":"text","text":"a\u003cb","cache_control":{"type":"ephemeral"}}],` +
		`"messages":[{"role":"user","content":"caf\u00e9 <&> 12345678901234567890 1.50"},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"make","n":12345678901234567890,"f":1.50}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":` + string(outputJSON) + `}]}],"tools":[]}`
	response := post(t, server.URL, body, nil)
	_, _ = io.ReadAll(response.Body)
	response.Body.Close()
	got := string((<-requests).body)
	if !strings.Contains(got, "TokenDefrag:") {
		t.Fatal("expected a condensed request")
	}
	for _, part := range []string{`"system":[{"type":"text","text":"a\u003cb","cache_control":{"type":"ephemeral"}}]`,
		`{"role":"user","content":"caf\u00e9 <&> 12345678901234567890 1.50"}`,
		`{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"make","n":12345678901234567890,"f":1.50}}]}`,
		`"tools":[]}`} {
		if !strings.Contains(got, part) {
			t.Fatalf("unedited bytes changed; missing %s in %s", part, got[:min(len(got), 600)])
		}
	}
}

func TestRejectionStopsFurtherRewritesInThatConversation(t *testing.T) {
	var bodies []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(data))
		if strings.Contains(string(data), "TokenDefrag:") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"usage":{"input_tokens":3,"output_tokens":4}}`)
	}))
	defer api.Close()
	server, _ := startMode(t, api.URL, func() string { return shadow.ModeLive })
	body := liveBody(t)
	for i := 0; i < 2; i++ {
		response := post(t, server.URL, body, nil)
		_, _ = io.ReadAll(response.Body)
		response.Body.Close()
	}
	// First request: rewrite rejected, original sent. Second: no new rewrite tried.
	if len(bodies) != 3 || bodies[2] != body {
		t.Fatalf("expected rejected rewrite, original, then original only: %d requests", len(bodies))
	}
}

func TestLiveSurvivesARestartWithTheSameRewrites(t *testing.T) {
	api, requests := upstream(t, func(w http.ResponseWriter) {
		_, _ = io.WriteString(w, `{"usage":{"input_tokens":3,"output_tokens":4}}`)
	})
	server, home := startMode(t, api.URL, func() string { return shadow.ModeLive })
	body := liveBody(t)
	response := post(t, server.URL, body, nil)
	_, _ = io.ReadAll(response.Body)
	response.Body.Close()
	first := (<-requests).body
	if string(first) == body {
		t.Fatal("fixture did not rewrite")
	}
	_ = server.Close()
	// A new engine over the same home must replay the stored rewrite.
	t.Setenv("TOKENDEFRAG_HOME", home)
	engine := shadow.NewLive(testPrices(t), rules.DefaultConfig())
	restarted, err := Start(Options{Upstream: api.URL, Engine: engine, Mode: func() string { return shadow.ModeLive }})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	response = post(t, restarted.URL, body, nil)
	_, _ = io.ReadAll(response.Body)
	response.Body.Close()
	if second := (<-requests).body; string(second) != string(first) {
		t.Fatal("a restarted proxy sent different bytes for the same conversation")
	}

	files, err := filepath.Glob(filepath.Join(home, "condensed", "*.txt"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one recovery file: %v, %v", files, err)
	}
	expired := time.Now().Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(files[0], expired, expired); err != nil {
		t.Fatal(err)
	}
	if removed := shadow.Retain(home, 30*24*time.Hour); removed != 1 {
		t.Fatalf("expired recovery files removed: %d", removed)
	}
	response = post(t, restarted.URL, body, nil)
	_, _ = io.ReadAll(response.Body)
	response.Body.Close()
	if got := (<-requests).body; string(got) != body {
		t.Fatal("replay with missing recovery must send the original request")
	}
}

func TestLiveForwardsOversizedRequestsUnchanged(t *testing.T) {
	old := maxShadowBody
	maxShadowBody = 1 << 10
	defer func() { maxShadowBody = old }()
	api, requests := upstream(t, func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"ok":true}`) })
	server, _ := startMode(t, api.URL, func() string { return shadow.ModeLive })
	body := liveBody(t)
	response := post(t, server.URL, body, nil)
	_, _ = io.ReadAll(response.Body)
	response.Body.Close()
	if got := <-requests; response.StatusCode != http.StatusOK || string(got.body) != body {
		t.Fatalf("an oversized request must pass through whole: status %d", response.StatusCode)
	}
}
