package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// The scripted agent knows the answer. Inspect the request before it gets
// that answer, so a successful shell check cannot mask a dropped middle row.
func TestQualityMiddleRecordOnWire(t *testing.T) {
	t.Setenv("TOKENDEFRAG_STRUCTURED", "json")
	tasks, err := LoadTasks("../../eval/tasks", []string{"middle-record"})
	if err != nil {
		t.Fatal(err)
	}
	mock := &MockAPI{}
	var original, packed atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var req mockRequest
		if json.Unmarshal(body, &req) == nil && len(req.Messages) == 3 {
			var msg struct{ Content []struct{ Content string } }
			if err := json.Unmarshal(req.Messages[2], &msg); err != nil || len(msg.Content) != 1 {
				t.Errorf("unexpected tool message: %v", err)
				return
			}
			out := msg.Content[0].Content
			switch {
			case strings.Contains(out, `"routingCode": "R8K-73Q"`):
				original.Add(1)
			case strings.Contains(out, `"columns":["recordNumber","processingStatus","routingCode"]`) && strings.Contains(out, `[123,"pending","R8K-73Q"]`):
				packed.Add(1)
			default:
				t.Error("routing code missing from provider request")
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		mock.serve(w, r)
	}))
	defer server.Close()
	results, err := Execute(context.Background(), Options{Tasks: tasks, Agent: ScriptedAgent{}, Upstream: server.URL, Prices: prices(t), Attempts: 1, Out: t.TempDir(), Mock: mock})
	if err != nil {
		t.Fatal(err)
	}
	if original.Load() != 1 || packed.Load() != 1 || len(results.Runs) != 2 {
		t.Fatalf("original=%d table=%d runs=%d", original.Load(), packed.Load(), len(results.Runs))
	}
	for _, run := range results.Runs {
		if !run.Passed || run.Error != "" || (run.Variant == TokenDefrag) != (run.Rewritten > 0) {
			t.Fatalf("unexpected run: %+v", run)
		}
	}
}
