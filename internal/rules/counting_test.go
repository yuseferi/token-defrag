package rules

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func TestMessageTokenUsesPythonStyleToolInput(t *testing.T) {
	input := map[string]any{"count": 1.5, "text": "<&>\né"}
	message := transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": "tool_use", "input": input}}}
	// Python json.dumps(..., ensure_ascii=False), with compact separators.
	want := tokens(`{"text":"<&>\né","count":1.5}`)
	if got := messageToken(message); got != want {
		t.Fatalf("tool input tokens = %d, want %d", got, want)
	}
}

func TestToolResultStructuredContentCountsImagesAndEveryTextBlock(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 16)...)
	png[16], png[19], png[20], png[23] = 0, 100, 0, 75 // 100 x 75 pixels
	image := map[string]any{"type": "image", "source": map[string]any{"type": "base64", "data": base64.StdEncoding.EncodeToString(png)}}
	message := transcript.Message{Role: "user", Content: []transcript.Block{{
		"type": "tool_result", "content": []any{map[string]any{"type": "text", "text": "12345678"}, image},
	}}}
	if got, want := messageToken(message), int64(12); got != want {
		t.Fatalf("structured result tokens = %d, want %d", got, want)
	}
}

func TestToolInputJSONMatchesPythonNumberForms(t *testing.T) {
	encoded := toolInputJSON(transcript.Block{"input": []any{1.0, 1e-7, 1e20, 1.5}})
	if encoded != `[1.0,1e-07,1e+20,1.5]` {
		t.Fatalf("unexpected Python-style numbers: %s", encoded)
	}
}

func TestToolInputJSONMapOrderDeterministic(t *testing.T) {
	first := toolInputJSON(transcript.Block{"input": map[string]any{"z": 1.0, "a": 2.0, "m": "<value>"}})
	for i := 0; i < 100; i++ {
		if got := toolInputJSON(transcript.Block{"input": map[string]any{"z": 1.0, "a": 2.0, "m": "<value>"}}); got != first {
			t.Fatalf("map iteration changed token input: %q != %q", got, first)
		}
	}
}

func TestToolInputJSONDoesNotHTMLEscape(t *testing.T) {
	encoded := toolInputJSON(transcript.Block{"input": map[string]any{"value": "<tag>&"}})
	var decoded any
	if json.Unmarshal([]byte(encoded), &decoded) != nil {
		t.Fatal("invalid tool input JSON")
	}
	if encoded != `{"value":"<tag>&"}` {
		t.Fatalf("unexpected encoding: %s", encoded)
	}
}
