package rules

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func textMessage(role, text string) transcript.Message {
	return transcript.Message{Role: role, Content: []transcript.Block{{"type": "text", "text": text}}}
}
func resultMessage(id, output string) transcript.Message {
	return transcript.Message{Role: "user", Content: []transcript.Block{{"type": "tool_result", "tool_use_id": id, "content": output}}}
}
func callMessage(id, name, path string) transcript.Message {
	return transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": "tool_use", "id": id, "name": name, "input": map[string]any{"file_path": path, "pattern": "needle"}}}}
}

func TestFingerprintUsesReferenceThinkingIdentity(t *testing.T) {
	message := transcript.Message{Role: "assistant", Content: []transcript.Block{{
		"type": "thinking", "signature": strings.Repeat("s", 65), "data": "ignored fallback",
	}}}
	first := fingerprintMessages([]transcript.Message{message})
	message.Content[0]["data"] = "changed fallback"
	if got := fingerprintMessages([]transcript.Message{message}); got != first {
		t.Fatal("fallback data changed a signed thinking fingerprint")
	}
	message.Content[0]["signature"] = strings.Repeat("s", 64) + "different"
	if got := fingerprintMessages([]transcript.Message{message}); got == first {
		t.Fatal("changed full signature must change the fingerprint")
	}
	delete(message.Content[0], "signature")
	first = fingerprintMessages([]transcript.Message{message})
	message.Content[0]["data"] = "different fallback"
	if got := fingerprintMessages([]transcript.Message{message}); got == first {
		t.Fatal("changed fallback data must change an unsigned thinking fingerprint")
	}
}

func TestFrozenReplayDeterministic(t *testing.T) {
	var output strings.Builder
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&output, "ordinary output line %04d with enough fixture content\n", i)
	}
	messages := []transcript.Message{textMessage("user", "request"), callMessage("call1", "Bash", "a.txt"), resultMessage("call1", output.String())}
	session := &Session{}
	cfg := DefaultConfig()
	first := Apply(session, messages, 10000, cfg)
	if len(first.Changes) != 1 || first.Changes[0].Rule != LargeOutputs {
		t.Fatalf("first plan: %#v", first.Changes)
	}
	messages = append(messages, textMessage("assistant", "done"), textMessage("user", "next request"))
	second := Apply(session, messages, 10000, cfg)
	if second.TotalSaved() != first.TotalSaved() {
		t.Fatalf("replay savings differ: %d != %d", second.TotalSaved(), first.TotalSaved())
	}
	got := second.Messages[2].Content[0]["content"]
	want := first.Messages[2].Content[0]["content"]
	if got != want {
		t.Fatal("frozen result was not replayed byte for byte")
	}
}

func TestPruneFiresOnNextPromptAndReplaysWithThinkingDrop(t *testing.T) {
	messages := longSyntheticConversation(true)
	session := &Session{FloorTokens: 10000, PreviousPrompt: 260000}
	cfg := DefaultConfig()
	first := ApplyRequest(session, Request{Messages: messages, ContextTokens: 260000, CacheTTL: time.Hour,
		ReadMultiplier: .05, WriteMultiplier: 2, Enforced: true}, cfg)
	if !first.NewPrune || !first.DropThinking {
		t.Fatalf("enforcing prune did not use drop_block: %#v", first)
	}
	if len(session.Prunes) != 1 {
		t.Fatal("prune not stored")
	}
	firstSummary := first.Messages[1].Content[0]["text"]
	laterMessages := append(cloneMessages(messages), textMessage("assistant", "more work"), resultMessage("new-tool", "new result"))
	later := ApplyRequest(session, Request{Messages: laterMessages, ContextTokens: 130000, CacheTTL: time.Hour, Enforced: true}, cfg)
	if later.NewPrune {
		t.Fatal("frozen replay should not be a new prune")
	}
	if later.Messages[1].Content[0]["text"] != firstSummary {
		t.Fatal("summary not replayed byte-identically")
	}
	if later.ReplaySaved == 0 {
		t.Fatal("frozen prune did not reduce subsequent prompt")
	}
	if later.Messages[0].Content[0]["text"] != "Build the synthetic importer" {
		t.Fatal("first prompt changed")
	}
}

func TestNewPruneUsesRawHistoryForBoundaryAndDroppedTokens(t *testing.T) {
	messages := longSyntheticConversation(false)
	originalBoundary := chooseBoundaryAfter(messages, warmConfig(), 1, 250000)
	insideID, outsideID := "tool-10", "tool-59"
	for i, block := range messages {
		if len(block.Content) == 0 {
			continue
		}
		id := stringField(block.Content[0], "tool_use_id")
		if id == insideID || id == outsideID {
			messages[i].Content[0]["content"] = strings.Repeat("large synthetic output\n", 1000)
		}
	}
	state := &Session{FloorTokens: 10000, PreviousPrompt: 260000, Rewrites: map[string]rewrite{}}
	// Replay a larger context with frozen rewrites inside and outside the span.
	state.Rewrites[insideID] = rewrite{Hash: hashText(strings.Repeat("large synthetic output\n", 1000)), Text: "short", Rule: LargeOutputs, OriginalTokens: 5500}
	state.Rewrites[outsideID] = rewrite{Hash: hashText(strings.Repeat("large synthetic output\n", 1000)), Text: "retained", Rule: LargeOutputs, OriginalTokens: 5500}
	plan := ApplyRequest(state, Request{Messages: messages, ContextTokens: 260000, CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2}, warmConfig())
	if !plan.NewPrune {
		t.Fatal("expected prune")
	}
	current := state.Prunes[0]
	if current.Boundary != originalBoundary {
		t.Fatalf("boundary used rewritten history: got %d want %d", current.Boundary, originalBoundary)
	}
	expectedDropped := int64(float64(messageTokens(messages[1:originalBoundary]))*pruneScale(messages, 250000)) - tokens(current.Summary)
	if current.DroppedTokens != expectedDropped {
		t.Fatalf("dropped uses rewritten prefix: got %d want %d", current.DroppedTokens, expectedDropped)
	}
	outsideSaved := int64(5500) - tokens("retained")
	if plan.SavedTokens != current.DroppedTokens+outsideSaved || plan.TotalSaved() != plan.SavedTokens {
		t.Fatalf("frozen rewrite overlap: saved=%d changes=%d dropped=%d retained=%d", plan.SavedTokens, plan.TotalSaved(), current.DroppedTokens, outsideSaved)
	}
	if plan.ReplaySaved != outsideSaved {
		t.Fatalf("visible replay does not match retained rewrite: got %d want %d", plan.ReplaySaved, outsideSaved)
	}
}

func TestHistoryBatchChoosesOneCandidatePerResult(t *testing.T) {
	original := strings.Repeat("synthetic large output line\n", 1500)
	messages := []transcript.Message{
		textMessage("user", "first"),
		callMessage("old", "Read", "fixture.txt"), resultMessage("old", original),
		callMessage("new", "Read", "fixture.txt"), resultMessage("new", original),
		textMessage("user", "oldest protected"), textMessage("user", "middle protected"), textMessage("user", "latest protected"),
	}
	cfg := warmConfig()
	cfg.HistoryMinSaving = 1
	plan := Apply(&Session{}, messages, 100000, cfg)
	if len(plan.Changes) != 1 || plan.Changes[0].Rule != StaleReads {
		t.Fatalf("one result generated overlapping candidates: %#v", plan.Changes)
	}
	want := tokens(original) - tokens(plan.Messages[2].Content[0]["content"].(string))
	if plan.SavedTokens != want || plan.Changes[0].Tokens != want {
		t.Fatalf("batch accounting differs from visible reduction: saved=%d change=%d want=%d", plan.SavedTokens, plan.Changes[0].Tokens, want)
	}
}

func TestReplacementPruneExcludesNewlyRemovedRewriteAndFingerprintMismatch(t *testing.T) {
	messages := longSyntheticConversation(false)
	state := &Session{FloorTokens: 10000}
	cfg := DefaultConfig()
	first := ApplyRequest(state, Request{Messages: messages, ContextTokens: 260000, CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2}, cfg)
	if !first.NewPrune {
		t.Fatal("expected initial prune")
	}
	oldBoundary := state.Prunes[0].Boundary
	var swallowedID string
	for _, message := range messages[oldBoundary:] {
		for _, block := range message.Content {
			if kind(block) == "tool_result" {
				swallowedID = stringField(block, "tool_use_id")
			}
		}
		if swallowedID != "" {
			break
		}
	}
	for _, message := range messages {
		for _, block := range message.Content {
			if stringField(block, "tool_use_id") == swallowedID {
				block["content"] = strings.Repeat("swallowed output\n", 1000)
			}
		}
	}
	original := strings.Repeat("swallowed output\n", 1000)
	state.Rewrites[swallowedID] = rewrite{Hash: hashText(original), Text: "short", Rule: LargeOutputs, OriginalTokens: 4500}
	more := longSyntheticConversation(false)[1:]
	for i := range more {
		for _, block := range more[i].Content {
			switch kind(block) {
			case "tool_use":
				block["id"] = "second-" + stringField(block, "id")
			case "tool_result":
				block["tool_use_id"] = "second-" + stringField(block, "tool_use_id")
			}
		}
	}
	messages = append(messages, more...)
	second := ApplyRequest(state, Request{Messages: messages, ContextTokens: 450000, At: time.Now().Add(2 * time.Hour), CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2}, cfg)
	if !second.NewPrune || state.Prunes[0].Boundary <= oldBoundary {
		t.Fatal("expected a replacement prune beyond the swallowed rewrite")
	}
	for _, change := range second.Changes {
		if change.ToolID == swallowedID {
			t.Fatal("newly removed rewrite remains in savings")
		}
	}
	if second.SavedTokens != state.Prunes[0].DroppedTokens || second.ReplaySaved != 0 {
		t.Fatalf("old prune or swallowed rewrite counted: saved=%d replay=%d dropped=%d", second.SavedTokens, second.ReplaySaved, state.Prunes[0].DroppedTokens)
	}
	state.Prunes = nil
	state.Rewrites[swallowedID] = rewrite{Hash: "wrong", Text: "short", Rule: LargeOutputs, OriginalTokens: 4500}
	third := ApplyRequest(state, Request{Messages: messages, ContextTokens: 450000, At: time.Now().Add(2 * time.Hour), CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2}, cfg)
	for _, change := range third.Changes {
		if change.ToolID == swallowedID {
			t.Fatal("fingerprint-mismatched rewrite manufactured savings")
		}
	}
}

func TestReplacementPruneEmptyIDDoesNotRetainOldPrune(t *testing.T) {
	messages := longSyntheticConversation(false)
	state := &Session{FloorTokens: 10000}
	cfg := DefaultConfig()
	first := ApplyRequest(state, Request{Messages: messages, ContextTokens: 260000, CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2}, cfg)
	if !first.NewPrune {
		t.Fatal("expected initial prune")
	}
	oldBoundary := state.Prunes[0].Boundary
	more := longSyntheticConversation(false)[1:]
	for i := range more {
		for _, block := range more[i].Content {
			switch kind(block) {
			case "tool_use":
				block["id"] = "second-" + stringField(block, "id")
			case "tool_result":
				block["tool_use_id"] = "second-" + stringField(block, "tool_use_id")
			}
		}
	}
	messages = append(messages, more...)
	messages = append(messages[:oldBoundary+1], append([]transcript.Message{{Role: "user", Content: []transcript.Block{{"type": "tool_result", "content": "malformed missing id"}}}}, messages[oldBoundary+1:]...)...)
	second := ApplyRequest(state, Request{Messages: messages, ContextTokens: 450000, At: time.Now().Add(2 * time.Hour), CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2}, cfg)
	if !second.NewPrune {
		t.Fatal("expected replacement prune")
	}
	if second.SavedTokens != state.Prunes[0].DroppedTokens {
		t.Fatalf("old prune retained alongside new drop via empty ID: saved=%d dropped=%d", second.SavedTokens, state.Prunes[0].DroppedTokens)
	}
}

func TestVisibleRewritesNeverRetainsPruneForMalformedEmptyID(t *testing.T) {
	messages := []transcript.Message{
		textMessage("user", "first"),
		{Role: "user", Content: []transcript.Block{{"type": "tool_result", "content": "malformed missing id"}}},
	}
	changes := []Change{{Rule: OldTurns, Tokens: 100000}, {Rule: LargeOutputs, Tokens: 500, ToolID: "known"}}
	kept := visibleRewrites(changes, messages, 1)
	if len(kept) != 0 {
		t.Fatalf("malformed empty tool ID retained an old prune: %#v", kept)
	}
}

func TestStoredPruneKeepsRewriteAccountingOutsideSpan(t *testing.T) {
	messages := longSyntheticConversation(false)
	state := &Session{FloorTokens: 10000}
	cfg := DefaultConfig()
	first := ApplyRequest(state, Request{Messages: messages, ContextTokens: 260000, CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2}, cfg)
	if !first.NewPrune {
		t.Fatal("expected initial prune")
	}
	boundary := state.Prunes[0].Boundary
	if boundary >= len(messages)-2 {
		t.Fatal("fixture needs a retained suffix")
	}
	var id string
	for _, message := range messages[boundary:] {
		for _, block := range message.Content {
			if kind(block) == "tool_result" {
				id = stringField(block, "tool_use_id")
			}
		}
		if id != "" {
			break
		}
	}
	if id == "" {
		t.Fatal("no retained tool result")
	}
	for _, message := range messages {
		for _, block := range message.Content {
			if stringField(block, "tool_use_id") == id {
				block["content"] = strings.Repeat("retained large output\n", 1000)
			}
		}
	}
	state.Rewrites[id] = rewrite{Hash: hashText(strings.Repeat("retained large output\n", 1000)), Text: "short retained output", Rule: LargeOutputs, OriginalTokens: 5500}
	later := ApplyRequest(state, Request{Messages: messages, ContextTokens: 130000, CacheTTL: time.Hour}, cfg)
	want := state.Prunes[0].DroppedTokens + 5500 - tokens("short retained output")
	if later.ReplaySaved != want || later.SavedTokens != want {
		t.Fatalf("retained rewrite lost from accounting: replay=%d saved=%d want=%d", later.ReplaySaved, later.SavedTokens, want)
	}
}

func TestNewPruneReplacesPreviousFrozenRecord(t *testing.T) {
	messages := longSyntheticConversation(false)
	session := &Session{FloorTokens: 10000, PreviousPrompt: 260000}
	cfg := DefaultConfig()
	first := ApplyRequest(session, Request{Messages: messages, ContextTokens: 260000, CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2}, cfg)
	if !first.NewPrune {
		t.Fatal("first prune missing")
	}
	oldSummary := first.Messages[1].Content[0]["text"]
	messages = append(messages, longSyntheticConversation(false)[1:]...)
	second := ApplyRequest(session, Request{Messages: messages, ContextTokens: 450000, At: time.Now().Add(2 * time.Hour), CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2}, cfg)
	if !second.NewPrune {
		t.Fatal("second prune should replace old boundary when history grows")
	}
	if len(session.Prunes) != 1 {
		t.Fatalf("old prune accumulated: %d", len(session.Prunes))
	}
	current := session.Prunes[0]
	firstDropped := int64(0)
	for _, change := range first.Changes {
		if change.Rule == OldTurns {
			firstDropped = change.Tokens
		}
	}
	if current.DroppedTokens <= firstDropped {
		t.Fatalf("replacement prune is not cumulative: first=%d current=%d", firstDropped, current.DroppedTokens)
	}
	if second.SavedTokens != second.TotalSaved() || second.ReplaySaved != second.TotalSaved()-current.DroppedTokens {
		t.Fatalf("replacement savings are not non-overlapping: saved=%d replay=%d changes=%d dropped=%d", second.SavedTokens, second.ReplaySaved, second.TotalSaved(), current.DroppedTokens)
	}
	if second.Messages[1].Content[0]["text"] == oldSummary {
		t.Fatal("replacement summary did not change")
	}
	later := ApplyRequest(session, Request{Messages: messages, ContextTokens: 130000, CacheTTL: time.Hour}, cfg)
	if later.NewPrune {
		t.Fatal("latest prune should replay, not create another")
	}
	if later.Messages[1].Content[0]["text"] != second.Messages[1].Content[0]["text"] {
		t.Fatalf("latest summary mismatch: boundary=%d messages=%d replayMessages=%d firstType=%s matches=%v replaySaved=%d dropped=%d", session.Prunes[0].Boundary, len(messages), len(later.Messages), kind(later.Messages[1].Content[0]), fingerprintMessages(messages[:session.Prunes[0].Boundary]) == session.Prunes[0].PrefixHash, later.ReplaySaved, session.Prunes[0].DroppedTokens)
	}
	var pruneChanges int
	for _, change := range later.Changes {
		if change.Rule == OldTurns {
			pruneChanges += change.Count
		}
	}
	if pruneChanges != 1 {
		t.Fatalf("latest prune applied %d times", pruneChanges)
	}
}

func TestPruneDefersWarmCacheAndFiresColdEarlier(t *testing.T) {
	messages := longSyntheticConversation(false)
	now := time.Now()
	session := &Session{FloorTokens: 10000, PreviousPrompt: 190000, LastRequest: now.Add(-time.Minute)}
	cfg := DefaultConfig()
	warm := ApplyRequest(session, Request{Messages: messages, ContextTokens: 190000, At: now, CacheTTL: time.Hour}, cfg)
	if warm.NewPrune {
		t.Fatal("190k must not trigger normal warm prune above 10k floor")
	}
	session.LastRequest = now.Add(-time.Minute)
	cold := ApplyRequest(session, Request{Messages: messages, ContextTokens: 190000, At: now.Add(2 * time.Hour), CacheTTL: time.Hour}, cfg)
	if !cold.NewPrune {
		t.Fatal("cold cache should trigger at 150k above floor")
	}
}

func longSyntheticConversation(thinking bool) []transcript.Message {
	messages := []transcript.Message{textMessage("user", "Build the synthetic importer")}
	for i := 0; i < 60; i++ {
		if i > 0 && i%5 == 0 {
			messages = append(messages, textMessage("user", "Handle the next synthetic case"))
		}
		blocks := []transcript.Block{}
		if thinking {
			blocks = append(blocks, transcript.Block{"type": "thinking", "thinking": "private reasoning", "signature": "signed"})
		}
		blocks = append(blocks, transcript.Block{"type": "tool_use", "id": fmt.Sprintf("tool-%d", i), "name": "Bash", "input": map[string]any{"command": "run fixture"}})
		messages = append(messages, transcript.Message{Role: "assistant", Content: blocks})
		messages = append(messages, resultMessage(fmt.Sprintf("tool-%d", i), strings.Repeat("synthetic compiler output with detail\n", 180)))
	}
	messages = append(messages, textMessage("assistant", "The synthetic cases pass."), textMessage("user", "Document the final result"))
	return messages
}

func TestThinkingPrefixProtectsHistory(t *testing.T) {
	messages := []transcript.Message{
		textMessage("user", "first"), callMessage("call1", "Read", "a.txt"), resultMessage("call1", strings.Repeat("old contents\n", 200)),
		{Role: "assistant", Content: []transcript.Block{{"type": "thinking", "thinking": "reasoning", "signature": "signed"}}},
		callMessage("call2", "Read", "a.txt"), resultMessage("call2", "new contents"), textMessage("user", "new prompt"),
	}
	plan := Apply(&Session{}, messages, 300000, DefaultConfig())
	if plan.NewPrune || plan.HistoryEdit {
		t.Fatal("history before signed thinking must not change")
	}
	block := plan.Messages[3].Content[0]
	if block["signature"] != "signed" || block["thinking"] != "reasoning" {
		t.Fatal("thinking block changed")
	}
}

func TestPruneOnlyAtPromptKeepsRecentAndPairs(t *testing.T) {
	messages := []transcript.Message{textMessage("user", "first")}
	for i := 0; i < 8; i++ {
		id := string(rune('a' + i))
		messages = append(messages, callMessage(id, "Read", "file.txt"), resultMessage(id, strings.Repeat("context ", 10000)), textMessage("user", "follow up request with enough distinct work"))
	}
	cfg := DefaultConfig()
	cfg.ThresholdTokens = 100
	cfg.KeepRecentTokens = 1000
	plan := Apply(&Session{}, messages, 300000, cfg)
	if !plan.NewPrune {
		t.Fatal("expected a prune at the new prompt")
	}
	if plan.Messages[0].Content[0]["text"] != "first" {
		t.Fatal("first prompt not preserved")
	}
	calls := map[string]bool{}
	for _, message := range plan.Messages {
		for _, block := range message.Content {
			if kind(block) == "tool_use" {
				calls[stringField(block, "id")] = true
			}
			if kind(block) == "tool_result" && !calls[stringField(block, "tool_use_id")] {
				t.Fatal("orphaned tool result")
			}
		}
	}
}

func TestTrimKeepsDiagnosticsHeadAndTail(t *testing.T) {
	var lines []string
	for i := 0; i < 500; i++ {
		lines = append(lines, "routine compiler information")
	}
	lines[0], lines[499] = "build started", "build finished"
	lines[120] = "ERROR: synthetic fixture failed"
	lines[180] = "[verify] settings.env:2 ROUTE_BACKUP expected quartz (reference LT-3857)"
	lines[240] = "./settings.go:21:13: undefined: BackupRoute"
	lines[300] = "Error: configuration invalid"
	for i := 1; i <= 6; i++ {
		lines[300+i] = fmt.Sprintf("    at frame%d (native)", i)
	}
	output := strings.Join(lines, "\n")
	trimmed := trimOutput(output, DefaultConfig(), "tool1", trimDigest(output))
	for _, required := range append([]string{lines[0], lines[120], lines[180], lines[240], lines[499]}, lines[300:307]...) {
		if !strings.Contains(trimmed, required) {
			t.Errorf("missing %q", required)
		}
	}
	if Tokens(trimmed) >= Tokens(output) {
		t.Fatal("trim did not shrink output")
	}
}

func TestPruneResumeReplay(t *testing.T) {
	messages := []transcript.Message{textMessage("user", "first")}
	for i := 0; i < 5; i++ {
		messages = append(messages, textMessage("assistant", strings.Repeat("completed synthetic work ", 100)), textMessage("user", "next request"))
	}
	cfg := DefaultConfig()
	cfg.ThresholdTokens = 1
	cfg.KeepRecentTokens = 1
	state := &Session{}
	plan := Apply(state, messages, 300000, cfg)
	if !plan.NewPrune {
		t.Fatal("expected prune")
	}
	resumed := append(cloneMessages(plan.Messages), textMessage("assistant", "later work"), textMessage("user", "another request"))
	replay := Apply(state, resumed, 130000, cfg)
	if replay.NewPrune {
		t.Fatal("resume should replay, not prune again")
	}
	if len(replay.Messages) != len(resumed) {
		t.Fatalf("resume reapplied raw boundary and discarded messages: got %d want %d", len(replay.Messages), len(resumed))
	}
	for i := range resumed {
		if resumed[i].Role != replay.Messages[i].Role || canonical(resumed[i].Content) != canonical(replay.Messages[i].Content) {
			t.Fatalf("resumed message %d changed", i)
		}
	}
	if replay.ReplaySaved != 0 || replay.SavedTokens != 0 {
		t.Fatalf("already-pruned usage claimed the same reduction again: replay=%d saved=%d", replay.ReplaySaved, replay.SavedTokens)
	}
}

func TestPruneResumeRequiresRetainedSuffix(t *testing.T) {
	messages := []transcript.Message{textMessage("user", "first")}
	for i := 0; i < 5; i++ {
		messages = append(messages, textMessage("assistant", strings.Repeat("completed synthetic work ", 100)), textMessage("user", "next request"))
	}
	cfg := DefaultConfig()
	cfg.ThresholdTokens = 1
	cfg.KeepRecentTokens = 1
	state := &Session{}
	plan := Apply(state, messages, 300000, cfg)
	if !plan.NewPrune {
		t.Fatal("expected prune")
	}
	resumed := append(cloneMessages(plan.Messages), textMessage("user", "another request"))
	resumed[2].Content[0]["text"] = "changed retained request"
	replay := Apply(state, resumed, 130000, cfg)
	if replay.NewPrune || replay.ReplaySaved != 0 || replay.Skipped["pruned_resume_suffix_mismatch"] != 1 {
		t.Fatalf("changed resumed suffix manufactured replay savings: %#v", replay)
	}
}

func TestNoMidTaskPrune(t *testing.T) {
	messages := []transcript.Message{textMessage("user", "first"), callMessage("id", "Read", "a.txt"), resultMessage("id", "small result")}
	cfg := DefaultConfig()
	cfg.ThresholdTokens = 1
	if Apply(&Session{}, messages, 300000, cfg).NewPrune {
		t.Fatal("must not prune during an open tool loop")
	}
}

func TestFileTextIsNeverShortened(t *testing.T) {
	text := strings.Repeat("a distinct line of source text\n", 3000)
	run := func(name string, input map[string]any) int {
		call := transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": "tool_use", "id": "c", "name": name, "input": input}}}
		plan := Apply(&Session{}, []transcript.Message{textMessage("user", "look"), call, resultMessage("c", text)}, 0, DefaultConfig())
		return len(plan.Changes)
	}
	for _, command := range []string{"cat main.go", "sed -n 1,900p internal/a.go", "head -n 4000 a.go"} {
		if run("Bash", map[string]any{"command": command}) != 0 {
			t.Errorf("%q was shortened", command)
		}
	}
	if run("Read", map[string]any{"file_path": "main.go"}) != 0 {
		t.Error("a file read was shortened")
	}
	for _, command := range []string{"go test ./...", "cat build.log", "cat a.txt | sort"} {
		if run("Bash", map[string]any{"command": command}) == 0 {
			t.Errorf("%q was not shortened", command)
		}
	}
}
