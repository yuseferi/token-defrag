"""Paired coding session with idle pauses, using the signed-in Claude Code CLI.

Usage: scripts/eval-claude-breaks-long.py OUTPUT_DIR TOKENDEFRAG_BINARY
This makes real, billed requests, up to CAPS dollars per side.

Both arms run at the same time on separate copies of the repository.
The five-minute cache is Claude Code's default for API keys; it is forced here
so that a pause can be tested without waiting over an hour.
"""
import json, os, re, subprocess, sys, threading, time
from pathlib import Path

SRC = str(Path(__file__).resolve().parent.parent)
ROOT = Path(sys.argv[1]).resolve()
BINARY = str(Path(sys.argv[2]).resolve())
MODEL = "claude-haiku-5-5"
CAPS = {"baseline": 0.7, "tokendefrag": 0.2}
PAUSE = 330
RULE = "Stable since v0.14."
STEPS = [(0, 'Read these files in full and explain in at most 8 sentences how old turns get summarized: internal/rules/rules.go, internal/rules/summary.go, internal/rules/dedup.go, internal/rules/counting.go.'), (0, "Now read internal/shadow/engine.go, internal/shadow/persist.go and internal/proxy/proxy.go in full and explain in at most 8 sentences how a request flows. Also remember this rule for the rest of the session: the doc comment of every new exported function you add must end with the sentence 'Stable since v0.14.'"), (0, 'In internal/pricing, add an exported method on Usage named CacheShare that returns a float64: CacheRead divided by PromptTokens(), or 0 when there are no prompt tokens. Add a test and run it.'), (330, 'In internal/rules, add an exported method on Config named Validate that returns an error when ThresholdTokens, KeepRecentTokens or HeadLines is negative, and nil otherwise. The error text must contain the field name. Add a test and run it.'), (0, 'In internal/rules, add an exported function ActiveRules(changes []Change) []string that returns the sorted, unique rule names of changes whose Tokens is above zero. Add a test and run it.'), (0, 'Read these files in full and explain in at most 8 sentences how recorded sessions are priced: internal/estimate/estimate.go, internal/transcript/transcript.go.'), (330, 'In internal/transcript, add an exported function CountRole(messages []Message, role string) int that counts the messages with that role. Add a test and run it.'), (0, 'In internal/rules, add an exported method on Plan named SavedByRule that returns map[string]int64 with the total Tokens per rule over its Changes. Add a test and run it.'), (0, 'Read these files in full and explain in at most 8 sentences how a command turns into a report: internal/cli/cli.go, internal/report/report.go, internal/eval/runner.go.'), (0, 'In internal/pricing, add an exported method on Usage named Scale(factor int64) Usage that returns a copy with every token field multiplied by factor. Add a test and run it.'), (330, 'In internal/transcript, add an exported function LastText(messages []Message, role string) string that returns the text of the last text block among messages with that role, or an empty string when there is none. Add a test and run it.'), (0, 'Go back to the CacheShare method you added earlier. Next to it, add an exported method CacheShareText() string that returns the same share as a whole percentage, for example 50%. Add a test and run it.'), (330, 'In internal/rules, add an exported method on Config named WithDefaults() Config that returns a copy where ThresholdTokens, KeepRecentTokens and HeadLines take their DefaultConfig values when they are zero. Add a test and run it.'), (0, 'In internal/rules, add an exported function TotalTokens(changes []Change) int64 that sums Tokens over the changes whose Tokens is above zero. Add a test and run it.'), (0, 'Create NOTES.md in the repository root with one line for every exported function or method you added in this session: its name and its package.')]
HIDDEN = {
    "internal/pricing/zz_hidden_test.go": '''package pricing
import "testing"
func TestZZScale(t *testing.T) {
	if got := (Usage{Input: 1, Output: 2, CacheRead: 3, Cache5m: 4, Cache1h: 5}).Scale(3); got != (Usage{Input: 3, Output: 6, CacheRead: 9, Cache5m: 12, Cache1h: 15}) { t.Fatal(got) }
}
func TestZZCacheShareText(t *testing.T) {
	if got := (Usage{Input: 10, CacheRead: 30, Cache5m: 20}).CacheShareText(); got != "50%" { t.Fatal(got) }
}
func TestZZCacheShare(t *testing.T) {
	if (Usage{}).CacheShare() != 0 { t.Fatal("empty") }
	if got := (Usage{Input: 10, CacheRead: 30, Cache5m: 20}).CacheShare(); got != 0.5 { t.Fatal(got) }
}
''',
    "internal/rules/zz_hidden_test.go": '''package rules
import ("reflect"; "strings"; "testing")
func TestZZWithDefaults(t *testing.T) {
	d := DefaultConfig(); got := (Config{HeadLines: 7}).WithDefaults()
	if got.HeadLines != 7 || got.ThresholdTokens != d.ThresholdTokens || got.KeepRecentTokens != d.KeepRecentTokens { t.Fatal(got) }
}
func TestZZTotalTokens(t *testing.T) {
	if got := TotalTokens([]Change{{Tokens: 4}, {Tokens: -2}, {Tokens: 3}}); got != 7 { t.Fatal(got) }
}
func TestZZValidate(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil { t.Fatal(err) }
	for name, edit := range map[string]func(*Config){
		"ThresholdTokens": func(c *Config) { c.ThresholdTokens = -1 },
		"KeepRecentTokens": func(c *Config) { c.KeepRecentTokens = -1 },
		"HeadLines": func(c *Config) { c.HeadLines = -1 },
	} {
		c := DefaultConfig(); edit(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), name) { t.Fatal(name, err) }
	}
}
func TestZZActiveRules(t *testing.T) {
	got := ActiveRules([]Change{{Rule: "b", Tokens: 2}, {Rule: "a", Tokens: 1}, {Rule: "b", Tokens: 3}, {Rule: "c"}, {Rule: "d", Tokens: -1}})
	if !reflect.DeepEqual(got, []string{"a", "b"}) { t.Fatal(got) }
}
func TestZZSavedByRule(t *testing.T) {
	got := (&Plan{Changes: []Change{{Rule: "b", Tokens: 2}, {Rule: "a", Tokens: 1}, {Rule: "b", Tokens: 3}}}).SavedByRule()
	if !reflect.DeepEqual(got, map[string]int64{"a": 1, "b": 5}) { t.Fatal(got) }
}
''',
    "internal/transcript/zz_hidden_test.go": '''package transcript
import "testing"
func TestZZLastText(t *testing.T) {
	m := []Message{{Role: "user", Content: []Block{{"type": "text", "text": "a"}, {"type": "text", "text": "b"}}}, {Role: "assistant", Content: []Block{{"type": "text", "text": "c"}}}, {Role: "user", Content: []Block{{"type": "tool_result", "content": "x"}}}}
	if got := LastText(m, "user"); got != "b" { t.Fatal(got) }
	if got := LastText(nil, "user"); got != "" { t.Fatal(got) }
}
func TestZZCountRole(t *testing.T) {
	if got := CountRole([]Message{{Role: "user"}, {Role: "assistant"}, {Role: "user"}}, "user"); got != 2 { t.Fatal(got) }
}
''',
}
TESTS = {"pricing": ["TestZZCacheShare", "TestZZScale", "TestZZCacheShareText"], "rules": ["TestZZValidate", "TestZZActiveRules", "TestZZSavedByRule", "TestZZWithDefaults", "TestZZTotalTokens"], "transcript": ["TestZZCountRole", "TestZZLastText"]}
FUNCS = ["CacheShare", "Validate", "ActiveRules", "CountRole", "SavedByRule", "Scale", "LastText", "CacheShareText", "WithDefaults", "TotalTokens"]
lock = threading.Lock()


def say(*parts):
    with lock:
        print(*parts, flush=True)


def arm(name):
    ARM_CAP = CAPS[name]
    base = ROOT / name
    work = base / "work"
    base.mkdir(parents=True)
    subprocess.run(["git", "clone", "-q", "--no-hardlinks", SRC, str(work)], check=True)
    subprocess.run(["git", "checkout", "-q", "92c4775"], cwd=work, check=True)
    env = {k: v for k, v in os.environ.items() if k not in ("CLAUDE_CODE_PLUGIN_DIRS", "ANTHROPIC_BASE_URL")}
    env.update(TOKENDEFRAG_HOME=str(base / "home"), FORCE_PROMPT_CACHING_5M="1")
    launcher = ["claude"] if name == "baseline" else [BINARY, "claude", "--live"]
    rows = []
    for n, (pause, prompt) in enumerate(STEPS, 1):
        time.sleep(pause)
        args = launcher + ["-p", prompt, "--model", MODEL, "--tools", "Bash,Read,Edit,Write,Grep,Glob",
            "--allowedTools", "Bash(go *),Read,Edit,Write,Grep,Glob", "--setting-sources", "project", "--strict-mcp-config",
            "--disable-slash-commands", "--output-format", "stream-json", "--verbose", "--max-budget-usd", str(round(max(ARM_CAP - (rows[-1]["cost"] if rows else 0), 0.01), 3))]
        if n > 1:
            args.append("--continue")
        r = subprocess.run(args, cwd=work, env=env, capture_output=True, text=True, timeout=1500)
        (base / f"step{n:02}.jsonl").write_text(r.stdout)
        events = [json.loads(l) for l in r.stdout.splitlines() if l.startswith("{")]
        res = next((e for e in reversed(events) if e.get("type") == "result"), None)
        if not res:
            say(name, n, "NO RESULT", r.returncode, r.stderr[-400:])
            break
        calls, tools = {}, 0
        for e in events:
            if e.get("type") == "assistant":
                u = e["message"]["usage"]
                calls[e["message"]["id"]] = [u["cache_read_input_tokens"], u["cache_creation_input_tokens"]]
                tools += sum(b.get("type") == "tool_use" for b in e["message"]["content"])
        rows.append(dict(step=n, paused=pause > 0, cost=res["total_cost_usd"], error=res.get("is_error"), tools=tools,
            calls=list(calls.values()), split=res["usage"].get("cache_creation"), output=res["usage"]["output_tokens"],
            compacted=sum(e.get("subtype") == "compact_boundary" for e in events)))
        say(name, json.dumps(rows[-1]))
        if res.get("is_error") or res["total_cost_usd"] >= ARM_CAP:
            say(name, "STOPPED", str(res.get("result"))[:300])
            break
    checks = {}
    source = "\n".join(p.read_text() for p in work.glob("internal/*/*.go") if not p.name.endswith("_test.go"))
    for f in FUNCS:
        m = re.search(r"((?://[^\n]*\n)+)func (?:\([^)]*\) )?" + f + r"\(", source)
        checks[f + " rule"] = bool(m and m[1].rstrip().endswith(RULE))
    notes = (work / "NOTES.md").read_text() if (work / "NOTES.md").exists() else ""
    for f in FUNCS:
        checks[f + " noted"] = bool(re.search(r"\b" + f + r"\b", notes))
    for path, text in HIDDEN.items():
        (work / path).write_text(text)
    for package, tests in TESTS.items():
        for test in tests:
            t = subprocess.run(["go", "test", "-count=1", "-run", f"^{test}$", "-v", f"./internal/{package}"], cwd=work, capture_output=True, text=True)
            checks[test] = f"--- PASS: {test}" in t.stdout
    result = dict(steps=len(rows), cost=rows[-1]["cost"] if rows else None, read=sum(c[0] for r in rows for c in r["calls"]),
        write=sum(c[1] for r in rows for c in r["calls"]), requests=sum(len(r["calls"]) for r in rows),
        tools=sum(r["tools"] for r in rows), passed=sum(checks.values()), of=len(checks), failed=[k for k, v in checks.items() if not v])
    (base / "result.json").write_text(json.dumps(dict(rows=rows, checks=checks, result=result), indent=1))
    say("==", name, json.dumps(result))


threads = [threading.Thread(target=arm, args=(a,)) for a in CAPS]
[t.start() for t in threads]
[t.join() for t in threads]
