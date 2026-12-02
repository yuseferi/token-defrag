package shadow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/rules"
)

func piRequest(op string) string {
	return fmt.Sprintf(`{"id":1,"op":%q,"session":"private-session","model":{"providerID":"anthropic","id":"claude-test"},"messages":[{"role":"user","content":[{"type":"text","text":"toy-sentinel prompt"}]},{"role":"assistant","content":[{"type":"tool-call","id":"c1","name":"bash","input":{"command":"run"}}]},{"role":"tool","content":[{"type":"tool-result","id":"c1","name":"bash","result":{"type":"text","value":%s}}]}]}`,
		op, mustJSON(strings.Repeat("toy-sentinel output\n", 3000)+"ERROR: synthetic diagnostic\n"))
}

func mustJSON(s string) string { data, _ := json.Marshal(s); return string(data) }

func TestPiStdioShadowIdentityAndPrivacy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	t.Setenv("TOKENDEFRAG_PI_MODE", "")
	if err := WriteMode(ModeLive); err != nil {
		t.Fatal(err)
	}
	engine := NewLive(testPrices(t), rules.DefaultConfig())
	var output bytes.Buffer
	if err := engine.ServeStdio(strings.NewReader(piRequest("pi_context")+"\n"), &output); err != nil {
		t.Fatal(err)
	}
	var reply stdioResponse
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &reply); err != nil {
		t.Fatal(err)
	}
	if !reply.OK || reply.Mode != ModeShadow || len(reply.Edits) != 0 || reply.Saved <= 0 {
		t.Fatalf("unexpected reply: %+v", reply)
	}
	data, err := os.ReadFile(engine.LedgerPath())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("toy-sentinel")) || bytes.Contains(data, []byte("private-session")) {
		t.Fatal("content leaked into ledger")
	}
	stats, err := ReadStats(engine.LedgerPath(), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Agents["pi"] == nil || stats.Agents["pi"].Requests != 1 || stats.Agents["opencode"] != nil {
		t.Fatalf("wrong identity: %+v", stats)
	}
	if _, err := os.Stat(filepath.Join(home, "state")); !os.IsNotExist(err) {
		t.Fatalf("shadow persisted state: %v", err)
	}
}

func TestPiStdioLiveExplicitAndOff(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	engine := NewLive(testPrices(t), rules.DefaultConfig())
	var out bytes.Buffer
	t.Setenv("TOKENDEFRAG_PI_MODE", "")
	if err := WriteMode(ModeLive); err != nil {
		t.Fatal(err)
	}
	_ = engine.ServeStdio(strings.NewReader(piRequest("pi_live_context")+"\n"), &out)
	var response stdioResponse
	_ = json.Unmarshal(bytes.TrimSpace(out.Bytes()), &response)
	if response.Mode != ModeShadow || len(response.Edits) != 0 {
		t.Fatalf("global live enabled Pi: %+v", response)
	}
	t.Setenv("TOKENDEFRAG_PI_MODE", "live")
	out.Reset()
	_ = engine.ServeStdio(strings.NewReader(piRequest("pi_live_context")+"\n"+`{"id":1,"op":"applied","applied":true}`+"\n"), &out)
	_ = json.Unmarshal(bytes.TrimSpace(out.Bytes()), &response)
	if !response.OK || response.Mode != ModeLive || len(response.Edits) != 1 || !strings.Contains(response.Edits[0].Text, "ERROR: synthetic diagnostic") {
		t.Fatalf("expected safe live edit: %+v", response)
	}
	if err := WriteMode(ModeOff); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	_ = engine.ServeStdio(strings.NewReader(piRequest("pi_live_context")+"\n"), &out)
	response = stdioResponse{}
	_ = json.Unmarshal(bytes.TrimSpace(out.Bytes()), &response)
	if response.Mode != ModeOff || len(response.Edits) != 0 {
		t.Fatalf("off did not bypass: %+v", response)
	}
}

func TestPiStdioRejectsInvalidOriginalPairing(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	t.Setenv("TOKENDEFRAG_PI_MODE", "live")
	engine := NewLive(testPrices(t), rules.DefaultConfig())
	input := strings.Replace(piRequest("pi_live_context"), `"id":"c1","name":"bash","result"`, `"id":"orphan","name":"bash","result"`, 1)
	var out bytes.Buffer
	if err := engine.ServeStdio(strings.NewReader(input+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var response stdioResponse
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &response); err != nil {
		t.Fatal(err)
	}
	if response.OK || response.Error != "invalid_original" || len(response.Edits) != 0 {
		t.Fatalf("invalid original was not rejected: %+v", response)
	}
}

func TestPiStatsTextDescribesContextObservations(t *testing.T) {
	stats := Stats{Mode: ModeShadow, Agents: map[string]*AgentStats{"pi": {
		Sessions: 1, Requests: 3, LiveRequests: 1, TokensSaved: 120, LiveTokensSaved: 80, Errors: 1,
	}}}
	var text bytes.Buffer
	if err := WriteText(&text, stats); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"Pi · 1 sessions · 3 context observations", "1 context observations returned edits", "not confirmed dispatches or provider usage", "Planning errors (context unchanged)"} {
		if !strings.Contains(text.String(), expected) {
			t.Fatalf("missing %q in %s", expected, text.String())
		}
	}
	for _, forbidden := range []string{"requests sent", "requests measured", "Usage is not visible", "for dollars run"} {
		if strings.Contains(text.String(), forbidden) {
			t.Fatalf("misleading %q in %s", forbidden, text.String())
		}
	}
}
