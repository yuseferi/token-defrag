package rules

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func encode(t *testing.T, messages []transcript.Message) string {
	t.Helper()
	data, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func pruneRequest(messages []transcript.Message, context int64, extra func(*Request)) Request {
	request := Request{Messages: messages, ContextTokens: context, CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2, Enforced: true}
	if extra != nil {
		extra(&request)
	}
	return request
}

// warmConfig allows summaries while the cache is warm, as --threshold does.
func warmConfig() Config {
	cfg := DefaultConfig()
	cfg.ThresholdTokens, cfg.ColdTriggerTokens, cfg.ColdKeepTokens, cfg.ColdKeptPrompts = 200000, 150000, 0, 0
	return cfg
}

func TestSummaryWaitsForTheCacheToExpire(t *testing.T) {
	messages := longSyntheticConversation(false)
	now := time.Now()
	for _, c := range []struct {
		idle, ttl time.Duration
		want      bool
	}{{time.Minute, time.Hour, false}, {59 * time.Minute, time.Hour, false}, {61 * time.Minute, time.Hour, true}, {6 * time.Minute, 5 * time.Minute, true}} {
		session := &Session{FloorTokens: 10000, LastRequest: now.Add(-c.idle)}
		plan := ApplyRequest(session, pruneRequest(messages, 260000, func(r *Request) { r.At, r.CacheTTL = now, c.ttl }), DefaultConfig())
		if plan.NewPrune != c.want {
			t.Errorf("idle %v with a %v cache: summarized=%v", c.idle, c.ttl, plan.NewPrune)
		}
	}
}

func TestSnapshotRestoreReplaysIdenticalBytes(t *testing.T) {
	messages := longSyntheticConversation(false)
	original := &Session{FloorTokens: 10000}
	first := ApplyRequest(original, pruneRequest(messages, 260000, nil), warmConfig())
	if !first.NewPrune {
		t.Fatal("expected a prune")
	}
	data, err := original.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreSession(data)
	if err != nil {
		t.Fatal(err)
	}
	later := append(cloneMessages(messages), textMessage("assistant", "more work"), resultMessage("new-tool", "new result"), textMessage("user", "next"))
	want := ApplyRequest(original, pruneRequest(later, 130000, nil), warmConfig())
	got := ApplyRequest(restored, pruneRequest(later, 130000, nil), warmConfig())
	if want.NewPrune || got.NewPrune {
		t.Fatal("a stored prune must replay, not repeat")
	}
	if encode(t, got.Messages) != encode(t, want.Messages) {
		t.Fatal("a restored session replayed different bytes than the original")
	}
	if _, err := RestoreSession([]byte(`{"v":99}`)); err == nil {
		t.Fatal("an unknown state version must not be replayed")
	}
	if _, err := RestoreSession([]byte(`not json`)); err == nil {
		t.Fatal("garbage must not restore")
	}
}

func TestRollbackForgetsOnlyWhatThePlanCreated(t *testing.T) {
	session := &Session{FloorTokens: 10000}
	messages := []transcript.Message{textMessage("user", "request"), callMessage("call1", "Bash", "a.txt"),
		resultMessage("call1", strings.Repeat("kept line of output\n", 1000))}
	first := Apply(session, messages, 10000, DefaultConfig())
	if len(first.Changes) == 0 || len(session.Rewrites) != 1 {
		t.Fatalf("expected one accepted rewrite: %#v", first.Changes)
	}
	mark := session.Mark()
	more := append(cloneMessages(messages), callMessage("call2", "Bash", "b.txt"), resultMessage("call2", strings.Repeat("second output line\n", 1000)))
	Apply(session, more, 10000, DefaultConfig())
	if len(session.Rewrites) != 2 {
		t.Fatalf("expected a second rewrite, have %d", len(session.Rewrites))
	}
	session.Rollback(mark)
	if _, kept := session.Rewrites["call1"]; !kept || len(session.Rewrites) != 1 {
		t.Fatalf("rollback must keep earlier rewrites and drop later ones: %v", session.Rewrites)
	}
}

func TestRollbackRestoresReplacedSummary(t *testing.T) {
	session := &Session{
		Prunes: []prune{{Summary: "accepted"}},
		recall: &recall{hits: 2, watermark: 5},
	}
	mark := session.Mark()
	session.recall.watermark++
	session.Prunes = []prune{{Summary: "rejected"}}
	session.recall = &recall{hits: 3, watermark: 10}
	session.Rollback(mark)
	if session.Prunes[0].Summary != "accepted" || session.recall.hits != 2 || session.recall.watermark != 5 {
		t.Fatal("rollback must restore the accepted summary and its recall state")
	}
}

func TestReplayOnlyCreatesNothingNew(t *testing.T) {
	messages := longSyntheticConversation(false)
	session := &Session{FloorTokens: 10000}
	plan := ApplyRequest(session, pruneRequest(messages, 260000, func(r *Request) { r.ReplayOnly = true }), DefaultConfig())
	if plan.NewPrune || len(plan.Changes) != 0 || len(session.Prunes) != 0 || len(session.Rewrites) != 0 {
		t.Fatalf("replay-only must not create rewrites: %#v", plan.Changes)
	}
}

func thinkingConversation() []transcript.Message {
	messages := longSyntheticConversation(true)
	return messages
}

func countThinking(messages []transcript.Message) int {
	count := 0
	for _, message := range messages {
		for _, block := range message.Content {
			if kind(block) == "thinking" {
				count++
			}
		}
	}
	return count
}

func TestStripThinkingRemovesBoundBlocksOnlyFromCompletedTurns(t *testing.T) {
	messages := thinkingConversation()
	session := &Session{FloorTokens: 10000}
	plan := ApplyRequest(session, pruneRequest(messages, 260000, func(r *Request) { r.StripThinking = true }), DefaultConfig())
	if !plan.NewPrune || plan.Prune == nil {
		t.Fatal("expected a prune")
	}
	if got := countThinking(plan.Messages); got != 0 {
		t.Fatalf("signed thinking from before the summary must not be sent: %d left", got)
	}
	edited := 0
	for _, message := range plan.Messages {
		if message.Edited {
			edited++
		}
	}
	if edited == 0 {
		t.Fatal("messages that lost thinking must be marked edited")
	}
	// A turn created after the prune keeps its thinking: it is bound to the
	// summarized history that every later request sends again.
	later := append(cloneMessages(messages),
		transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": "thinking", "thinking": "new", "signature": "sig-new"}, {"type": "tool_use", "id": "late", "name": "Bash", "input": map[string]any{"command": "x"}}}},
		resultMessage("late", "output"))
	replay := ApplyRequest(session, pruneRequest(later, 130000, func(r *Request) { r.StripThinking = true }), DefaultConfig())
	if replay.NewPrune {
		t.Fatal("expected a replay")
	}
	if got := countThinking(replay.Messages); got != 1 {
		t.Fatalf("exactly the post-summary turn's thinking must survive, got %d", got)
	}
	again := ApplyRequest(session, pruneRequest(later, 130000, func(r *Request) { r.StripThinking = true }), DefaultConfig())
	if encode(t, again.Messages) != encode(t, replay.Messages) {
		t.Fatal("replays must be byte-identical")
	}
}

func TestShadowPlansKeepThinkingForAccounting(t *testing.T) {
	plan := ApplyRequest(&Session{FloorTokens: 10000}, pruneRequest(thinkingConversation(), 260000, nil), DefaultConfig())
	if !plan.NewPrune || countThinking(plan.Messages) == 0 {
		t.Fatal("without StripThinking the estimate keeps the kept turns as they are")
	}
}

func TestPruneOmitsThinkingOnlyMessagesFromKeptTurns(t *testing.T) {
	messages := thinkingConversation()
	thinkOnly := func(kind string) transcript.Message {
		return transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": kind}}}
	}
	index := len(messages) - 1
	messages = append(slices.Clone(messages[:index]), thinkOnly("thinking"), thinkOnly("redacted_thinking"), messages[index])
	if err := Validate(messages); err != nil {
		t.Fatalf("fixture is invalid: %v", err)
	}
	session := &Session{FloorTokens: 10000}
	request := pruneRequest(messages, 260000, func(r *Request) { r.StripThinking = true })
	plan := ApplyRequest(session, request, DefaultConfig())
	if !plan.NewPrune || plan.Prune.Boundary >= index {
		t.Fatal("fixture must summarize history and keep the turns with thinking-only messages")
	}
	if err := Validate(plan.Messages); err != nil {
		t.Fatalf("summary left an invalid message: %v", err)
	}
	request.ContextTokens = 130000
	replay := ApplyRequest(session, request, DefaultConfig())
	if replay.NewPrune || encode(t, replay.Messages) != encode(t, plan.Messages) {
		t.Fatal("frozen rewrite did not replay identically")
	}
}

func TestPruneKeepsSystemMessagesAndReplaysWithTrailingSystem(t *testing.T) {
	first := textMessage("system", "Always report the result")
	toolChange := transcript.Message{Role: "system", Content: []transcript.Block{{"type": "tool_removal", "tool": map[string]any{"type": "tool_reference", "name": "old_tool"}}}}
	latest := textMessage("system", "Synthetic reminder on the latest prompt")
	messages := longSyntheticConversation(false)
	messages = slices.Insert(messages, 3, toolChange)
	messages = append(slices.Insert(messages, 1, first), latest)
	if err := Validate(messages); err != nil {
		t.Fatalf("fixture is invalid: %v", err)
	}
	session := &Session{FloorTokens: 10000}
	request := pruneRequest(messages, 260000, func(r *Request) { r.StripThinking = true })
	plan := ApplyRequest(session, request, DefaultConfig())
	if !plan.NewPrune || session.Prunes[0].CarriedSystems != 2 {
		t.Fatal("trailing system message hid a user prompt, or older system messages were lost")
	}
	if err := Validate(plan.Messages); err != nil {
		t.Fatalf("new summary is invalid: %v", err)
	}
	want := encode(t, []transcript.Message{first, toolChange, latest})
	var got []transcript.Message
	for _, m := range plan.Messages {
		if m.Role == "system" {
			got = append(got, m)
		}
	}
	if encode(t, got) != want {
		t.Fatal("summary changed the system messages or their order")
	}
	request.ContextTokens = 130000
	replay := ApplyRequest(session, request, DefaultConfig())
	if replay.NewPrune || encode(t, replay.Messages) != encode(t, plan.Messages) {
		t.Fatal("frozen rewrite did not replay identically")
	}
	request.Messages = replay.Messages
	resumed := ApplyRequest(session, request, DefaultConfig())
	if resumed.NewPrune || resumed.Skipped["pruned_resume_suffix_mismatch"] != 0 || encode(t, resumed.Messages) != encode(t, replay.Messages) {
		t.Fatal("request containing the existing summary did not resume")
	}
}

func TestPruneDoesNotRelocateTurnScopedSystemMessage(t *testing.T) {
	note := textMessage("system", "For this turn only")
	note.ClearAt = "next_user_message"
	messages := slices.Insert(thinkingConversation(), 1, note)
	request := pruneRequest(messages, 260000, func(r *Request) { r.StripThinking = true })
	plan := ApplyRequest(&Session{FloorTokens: 10000}, request, DefaultConfig())
	if plan.NewPrune || plan.Skipped["prune_turn_scoped_system_message"] != 1 || encode(t, plan.Messages) != encode(t, messages) {
		t.Fatalf("summary must not relocate turn-scoped system content: prune=%v, skips=%v", plan.NewPrune, plan.Skipped)
	}
}

func TestUneditedMessagesKeepTheirOrigin(t *testing.T) {
	messages := longSyntheticConversation(false)
	for i := range messages {
		messages[i].Origin = i + 1
	}
	plan := ApplyRequest(&Session{FloorTokens: 10000}, pruneRequest(messages, 260000, nil), DefaultConfig())
	if !plan.NewPrune {
		t.Fatal("expected a prune")
	}
	for i, message := range plan.Messages {
		switch {
		case i == 1 && message.Origin != 0:
			t.Fatal("the summary is TokenDefrag's own message")
		case i > 1 && (message.Origin == 0 || message.Edited):
			t.Fatalf("kept message %d lost its origin or was marked edited", i)
		}
	}
}

func TestLiveSkipsHistoryEditsThatWouldPrecedeSignedThinking(t *testing.T) {
	read := func(id string) []transcript.Message {
		return []transcript.Message{callMessage(id, "Read", "a.txt"), resultMessage(id, strings.Repeat("same file line\n", 1500))}
	}
	messages := []transcript.Message{textMessage("user", "start")}
	messages = append(messages, transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": "thinking", "thinking": "t", "signature": "sig"}, callMessage("r1", "Read", "a.txt").Content[0]}})
	messages = append(messages, resultMessage("r1", strings.Repeat("same file line\n", 1500)))
	messages = append(messages, read("r2")...)
	messages = append(messages, textMessage("assistant", "done"), textMessage("user", "next"))
	live := ApplyRequest(&Session{FloorTokens: 1000}, pruneRequest(messages, 30000, func(r *Request) { r.StripThinking = true }), DefaultConfig())
	if live.HistoryEdit || live.Skipped["history_edit_before_thinking"] == 0 {
		t.Fatalf("live mode must leave history before thinking alone: %#v %v", live.Changes, live.Skipped)
	}
	shadowPlan := ApplyRequest(&Session{FloorTokens: 1000}, pruneRequest(messages, 30000, nil), DefaultConfig())
	if shadowPlan.Skipped["history_edit_before_thinking"] != 0 {
		t.Fatal("shadow estimates are unaffected")
	}
}
