# Paired eval

The offline estimate and shadow mode both hold the agent's behaviour fixed. The
paired eval is how TokenDefrag tests the part they cannot: run the same coding
tasks **with and without** TokenDefrag, and compare what each run was billed and
whether its task still passes.

```sh
task build
tokendefrag eval run --mock                       # offline, free: checks the whole pipeline
tokendefrag eval run --mock --agent claude        # real Claude Code against the mock model, free

# free, with a real model running locally in Ollama (no account or key)
ollama pull qwen3-coder:30b
printf 'FROM qwen3-coder:30b\nPARAMETER num_ctx 32768\n' > Modelfile && ollama create qwen3-coder-32k -f Modelfile
tokendefrag eval run --agent claude --upstream http://127.0.0.1:11434 --model qwen3-coder-32k \
  --simulate-as claude-sonnet-5-5 --task quick-fix,noisy-build,json-report

export TOKENDEFRAG_EVAL_API_KEY=sk-ant-...        # a key you are happy to spend
tokendefrag eval run --budget 5 --yes             # real model calls, hard-capped at $5
tokendefrag eval report                           # re-render eval-results/REPORT.md
```

## Claude Code sessions with breaks

**2026-12-28, Claude Haiku 5.5, real requests.** Claude Code 2.1.352 worked through the same seven steps on
two copies of this repository at commit `92c4775`: read seven source files, then add five functions with
tests. Both sides ran at the same time. There was a 330-second break before steps 4 and 6, and
`FORCE_PROMPT_CACHING_5M=1` set a five-minute cache so the breaks outlasted it.

Ten checks ran afterwards: five hidden tests of the new functions, and whether each function followed a
comment rule given in step 2, before the summary.

| Pair | Side | Reported cost | Cache writes | Cache reads | Requests | Checks |
|---|---|---:|---:|---:|---:|---:|
| 1 | Without | $0.0566 | 257,584 | 1,693,994 | 24 | 10/10 |
| 1 | TokenDefrag | $0.0410 | 179,574 | 1,192,459 | 25 | 10/10 |
| 2 | Without | $0.0537 | 244,031 | 1,535,845 | 23 | 10/10 |
| 2 | TokenDefrag | $0.0432 | 177,063 | 1,399,352 | 28 | 10/10 |
| 3 | Without | $0.0538 | 235,568 | 1,733,832 | 26 | 10/10 |
| 3 | TokenDefrag | $0.0395 | 164,778 | 1,191,884 | 25 | 10/10 |

The total fell from $0.1640 to $0.1237, **24.6% lower**. No request passed 100,000 tokens, where Haiku's
price rises, so that didn't affect the result. The same token counts at Sonnet 5.6 list prices also come
out about 25% lower; that is a calculation, not a Sonnet run.

After the summary, Claude reread `internal/rules/rules.go` in all three TokenDefrag runs and in none of
the others. It never reopened a stored original.

**Limits.** One task, one repository and one small model. The session was built around breaks. Without
one that outlasts the cache, no summary runs and there is little or nothing to save.

```sh
# Real, billed requests: up to $0.25 per side.
python3 scripts/eval-claude-breaks.py /tmp/breaks bin/tokendefrag
```

### The same seven steps on Opus 5.6

**2026-12-28, one run, real requests.** Same steps, breaks and checks, with the current defaults.

| Side | Reported cost | Cache writes | Cache reads | Requests | Checks |
|---|---:|---:|---:|---:|---:|
| Without | $1.7114 | 242,127 | 1,436,321 | 22 | 10/10 |
| TokenDefrag | $1.1365 | 144,325 | 916,628 | 26 | 10/10 |

**33.6% lower.** Before the first break the two sides had cost $0.587 and $0.570. One run can't show how much
the result varies.

### Longer session: 15 steps, four breaks

**2026-12-28, Claude Haiku 5.5, real requests, three runs.** This extends the session above with more files
to read, five more functions, a return to code written before the first summary, and a final list of
everything added. Thirty checks ran afterwards. TokenDefrag used the current defaults: summarize past
30,000 tokens and keep about 20,000 tokens of recent work. The seven-step runs used 40,000 for both.

| Run | Side | Reported cost | Cache writes | Cache reads | Requests | Checks |
|---|---|---:|---:|---:|---:|---:|
| 1 | Without | $0.4730 | 594,606 | 3,811,707 | 41 | 30/30 |
| 1 | TokenDefrag | $0.0618 | 242,638 | 1,732,596 | 51 | 30/30 |
| 2 | Without | $0.4572 | 555,419 | 3,826,682 | 43 | 30/30 |
| 2 | TokenDefrag | $0.0665 | 240,537 | 1,994,965 | 54 | 30/30 |
| 3 | Without | $0.4776 | 566,047 | 3,790,680 | 41 | 30/30 |
| 3 | TokenDefrag | $0.0588 | 228,365 | 1,573,766 | 46 | 30/30 |

The total fell from $1.4078 to $0.1871, **86.7% lower**. Haiku costs five times more once a request passes
100,000 tokens. Every run without TokenDefrag passed that and none with it did. At Sonnet 5.6 list prices,
which have no such jump, the same token counts come out **48.2% lower**; that is a calculation.

The earlier settings ran alongside in all three: 83.3% lower on Haiku, 35.4% at Sonnet prices, and 30/30 each time.

TokenDefrag made 151 requests against 125 and wrote 19% more output, partly to reread files. That is
included. On one developer's recorded history the new defaults left 53% of later-mentioned names in context,
down from 65%.

```sh
# Real, billed requests: up to $0.90 for both sides.
python3 scripts/eval-claude-breaks-long.py /tmp/long bin/tokendefrag
```

### Earlier versions that cost more

- **Summarizing a warm cache, v0.13.0:** one pair of a 108-file reading session on Claude Sonnet 5.6 cost
  **$3.36 with TokenDefrag and $2.86 without**, 18% more. Both answered all 108 items correctly. The
  summary came at the ninth of eleven prompts and discarded a cache that was still in use. Without
  TokenDefrag, Claude Code compacted the conversation itself at about 410,000 tokens.
- **Shortening file reads:** in the first run of the session above on Sonnet 5.6, Claude opened
  stored originals six times to get the missing text. TokenDefrag was 42% more expensive by step 3. The run then
  stopped at an account spend limit, so it has no final result.

TokenDefrag now waits for the cache to expire and never shortens a file read.

## Native full-context comparison

The Bash hook can't condense older turns. To isolate that difference we used real Claude
Code CLI 2.1.352 with a scripted loopback provider and no tools. Each turn resumed the
conversation in a new process. The mock emitted long, repetitive assistant replies and
reported simulated usage (serialized message bytes divided by four). The table sums the
UTF-8 byte lengths of the compact JSON `messages` arrays from the last matching request
per turn. These are **not measured provider tokens**, network transfer sizes or cost savings.

| Fixture | Baseline | Bash hook | Native full context | CLI proxy |
|---|---:|---:|---:|---:|
| 10 turns, 1M model option, auto-compact set to 900k | 6,734,810 | 6,734,810 | 4,536,200 (−32.6%) | 4,536,200 (−32.6%) |
| 21 turns, default 200k window | 6,696,900 | Not run | 6,302,495 (−5.9%) | 6,696,900 |

The first fixture deliberately raises the built-in compaction threshold to compare
history planners. Both full-context paths first summarized on turn 8. The Desktop-bundled
2.1.337 executable, invoked from a terminal, produced the same baseline and native totals.
The second fixture uses shorter replies. The native planner's window-aware trigger and
cache checks deferred summarization until turn 21; through turn 20 it saved nothing.
An earlier default-window trial with much longer replies hit Claude's own compaction first.
The native test checks for the first and three recent prompt markers and the first reply in
local recovery. The mock does not test factual recall, tool choices or real-model task quality.

```sh
task build
python3 scripts/eval-claude-native.py bin/tokendefrag
python3 scripts/eval-claude-native.py bin/tokendefrag --standard baseline native proxy
```

The [short-output fixture](#native-bash-hook) also runs the session-scoped mod, which
reduced the repeated log to 383 characters with the Opus 5.6 model ID. Native shadow and a forced HTTP 400 fallback delivered the original
20,311 characters. The test checks the rejection ledger and standalone hook bypass.
This is separate from the earlier in-app Desktop Bash test.

### Desktop full-context result

**Failed in app, so the Desktop plugin was removed before release.** These notes record what
we tried; the commands no longer exist. A local-scope installation in an isolated project appeared in
Claude Desktop's plugin list (Claude Code 2.1.355). The signed-in model found the hidden
diagnostic but reported neither the repeated-line marker nor a recovery filename. There
was no native ledger record. The same bundled executable loaded the installed plugin
and shortened the fixture when invoked from a terminal against a loopback mock.

Two limitations matter. Claude's [managed policy](https://code.claude.com/docs/en/plugins/mods/admin#know-what-happens-by-default)
can withhold engine events from user mods. Separately, an isolated planner replay with
the session's model ID (`claude-opus-5-6`) originally recorded `live_unpriced_model`.
After adding that rate, the isolated planner priced and edited the request. Against a
loopback mock, both CLI 2.1.352 and the Desktop executable 2.1.355 retained the diagnostic
in 383 characters with either full requests or a simulated Bash-only route.

The signed-in Opus 5.6 retest with plugin 0.2.0 returned the correct reference but no
marker or recovery filename. Neither a native step nor a Bash fallback was recorded.
The cause remains unconfirmed. The successful in-app test used the separate Bash hook.

### Local model recall checks

Run with Ollama serving `gemma4:e2b` on loopback. The script uses the Claude Sonnet 4.6
pricing profile for planning only. Gemma receives the original and optimized text separately
and answers an exact-match question. Token counts come from Ollama's `prompt_eval_count`.
These are paired retrieval probes, not autonomous coding tasks or Anthropic usage.

```sh
task build
python3 scripts/eval-native-recall.py bin/tokendefrag
python3 scripts/eval-native-recall.py bin/tokendefrag --history
```

The first five cases exposed a regression: the baseline answered 5/5 but the native
planner removed an unmarked identifier in one log (4/5). Trimming now also retains
outlier lines and their neighbours when at least 80% of lines share a template ignoring
decimal runs. This heuristic can still miss changes expressed only in numbers or facts
in mixed logs. Two additional fixtures tested a deployment alias and a ticket.

| Revised fixture | Baseline prompt tokens | Optimized prompt tokens | Exact answers |
|---|---:|---:|---|
| Repeated progress with an error | 8,455 | 191 | Both correct |
| Numbered log with an error | 8,445 | 2,216 | Both correct |
| Pending JSON record | 8,573 | 4,253 | Both correct |
| Unmarked routing ID | 8,433 | 2,203 | Both correct |
| Short control | 51 | 51 | Both correct |
| Deployment alias | 11,170 | 2,604 | Both correct |
| Approval ticket | 9,623 | 2,711 | Both correct |

All seven pairs also passed on a repeat (54,750 versus 14,244 tokens in total,
compared with 54,750 versus 14,229 above). Temporary recovery paths vary between runs.

One additional 29-turn synthetic history checked recall of an initial project ID, an
earlier rollback region and a recent ticket together. Both answers were correct (15,164
versus 7,833 prompt tokens for the final question). We simulated previous usage to
exercise the production summary trigger within a 32k local model. Those counts are not
whole-session totals. No model was asked to fetch recovery files.

### Upgrade smoke test

We verified the published v0.12.0 macOS ARM64 archive against its release checksum,
installed its live Claude hook and OpenCode plugin in temporary configuration directories,
and replaced the executable at the same path with the candidate. The live preferences
survived. Refresh upgraded the old plugin, repeated refresh was stable, a user edit was
protected, and uninstall preserved unrelated Claude settings. This tested binary replacement,
not a Homebrew transaction.

## Native Bash hook

Run `task build` and `python3 scripts/eval-claude-hook.py bin/tokendefrag` with Python 3
and Claude Code on PATH. The script uses a temporary home and settings directory for each
case, a dummy API key and a loopback Messages API. It installs the hook through the CLI,
asks Claude Code to run `cat fixture.log`, and inspects the **next request** at the mock.
The mock scripts the command and final reply. Its usage fields are placeholders.

![Synthetic Bash output in characters for baseline, hook shadow, hook live and proxy live](assets/hook-comparison.png)

| Mode | Tool-result characters | Diagnostic TD-4821 |
|---|---:|---|
| Plain Claude Code | 20,311 | present |
| Native hook, shadow | 20,311 | present |
| Native hook, live | 471 | present |
| Shadow proxy with live hook installed | 20,311 | present |
| Live proxy with live hook installed | 471 | present |

Claude Code CLI 2.1.352 and the macOS Desktop bundle’s Claude Code 2.1.337 produced
the same counts when invoked from the terminal. Both shadow runs matched the original
text. The live hook saved the fixture for recovery. The test deliberately repeats two
progress lines 420 times each around one diagnostic. The recovery path length can change
the measured count across machines. The result says little about unique output, full prompt
tokens, subscription usage or task accuracy. Desktop Chat and Cowork are outside this test.

## Desktop smoke tests

On December 27, 2026, we opened a temporary project in each macOS app and asked a
signed-in model to run `cat fixture.log` once. Two sets of 420 identical progress lines
surrounded a randomly generated diagnostic. The prompt supplied neither the diagnostic
nor the recovery filename. Both models returned the correct reference, the marker for
419 additional repetitions and the matching recovery filename.

| App | Setup | Evidence |
|---|---|---|
| Claude Desktop, local Code mode | Project-local `PostToolUse` wrapper calling the branch build with `claude-hook --live` | The hook received 20,203 characters of stdout and returned 408. The saved original matched Bash stdout. |
| OpenCode Desktop | Local server 2.4.5, installed TokenDefrag 0.10.2 engine and matching V2 plugin source | The saved original matched the 20,204-byte fixture. The ledger estimated 4,963 tokens removed. We didn't capture the outgoing request. |

These are single-session checks on a repetitive log. They verify diagnostic retention and
recovery in those configurations, not general model quality or billing savings. The Claude
test did not exercise user-level hook installation in Desktop, and the OpenCode test did
not use the candidate release binary.

## How a run works

For every task, attempt, and variant (baseline first, then TokenDefrag, so both
see the same provider conditions):

1. Copy the task's `repo/` into a fresh directory, run its `setup`, and commit
   it, so every attempt starts identically.
2. Start a proxy for this run only. **Baseline** forwards every request
   unchanged. **TokenDefrag** sends the condensed request: stored rewrites are
   replayed, new ones are validated, and every original a stub points at is
   written to the run's own recovery directory before the request goes out. If
   the provider rejects a condensed request with a client error, the original is
   sent instead and the fallback is counted.
3. Run the agent headless on each prompt in order. Claude Code runs as
   `claude -p` (later prompts with `--continue`), with its own empty config
   directory and only `TOKENDEFRAG_EVAL_API_KEY`. Saved logins, settings, and
   other `ANTHROPIC_*` or `CLAUDE_*` variables are never passed on.
4. Run the task's `check`. Exit status 0 is a pass.
5. Price the usage the API reported for every request. That is the run's cost.

The budget is enforced in the proxy. Before each request is sent, its worst
case (its whole prompt as a cache write plus its full `max_tokens` of output)
is checked against what is left; if it does not fit, the request gets `402`
and the run stops. A request whose usage cannot be priced also stops the run.
Claude Code can send a few requests in parallel, so the total can pass the
budget by at most those in flight. Eval rewrites are isolated to these per-run
proxies. For everyday use, `tokendefrag claude --live` opts into rewriting.
OpenCode live mode supports fresh tool outputs but is outside this paired eval.

### What a run stores

Each run directory under `--out` (created owner-only, `0700`) holds the working
copy, the agent's raw output in `agent.log` (`0600`; it contains the prompts and
the model's replies), the run's numeric ledger, and the originals stored for
recovery. Delete `eval-results/` when you no longer need it.

Task `setup` and `check` commands run with a minimal environment (`PATH`, `HOME`,
locale, and Go variables) and no credentials, but a working copy is not an OS
sandbox: run only tasks you trust.

## The tasks

[`eval/tasks/`](../eval/tasks) holds synthetic tasks, each with a check a
correct solution passes:

| Task | What it exercises | Check |
|---|---|---|
| `quick-fix` | A one-line Go bug. Short sessions should be left alone. | `go test ./...` |
| `noisy-build` | A build log of thousands of lines with ANSI colour, progress redraws, and repeated warnings around one real error. | `./build.sh` succeeds |
| `json-report` | An API tool printing 400 issues as pretty JSON; the agent filters them. | exact answer file |
| `middle-record` | A 240-record report with one pending item in the middle. | exact routing code and newline |
| `long-session` | Ten prompts reading 108 files, far past 200k tokens, then a question about the first files. | `SUMMARY.md` names at least 100 of 108 modules and owners |

`long-session` is the one that tests old-turn summaries for quality: its last
prompt needs details from turns that were condensed long before.

## Structured output checks

From a checkout, run `task quality` to test the planner without credentials. It checks
that each candidate actually saved tokens, kept a recoverable original, passed request
validation and replayed after restart. The tests also check individual records, match order,
overlapping line ranges and cases where the planner must leave the result intact.

```sh
task build
TOKENDEFRAG_STRUCTURED=1 bin/tokendefrag eval run --mock --task middle-record,json-report --attempts 1
```

The mock scripts its answers. For a model evaluation, use the local or budgeted setup above
with `--task middle-record` and `TOKENDEFRAG_STRUCTURED=json`. Check the treatment ledger for
`json_table` and the agent log for extra reads or filters. A pass without that rule firing
doesn't test table comprehension. The historical results below predate `middle-record`.

### Synthetic cost comparison

| `TOKENDEFRAG_STRUCTURED` | Standard savings | Extended savings |
|---|---:|---:|
| Unset | 46.5% | 26.6% |
| `grep,overlap` | 46.6% | 26.6% |
| `1` (all three) | 42.5% | 20.9% |

These are offline API-equivalent cost estimates for the seed-42 corpora. Neither corpus
contains explicit overlapping read ranges, so the second row measures grep grouping alone.
The all-rules run kept complete JSON tables where the default large-output trim could omit
records. The reduction in estimated savings reflects that extra context. To compare a setting
without changing the published reports, run `TOKENDEFRAG_STRUCTURED=1 go run ./bench` or
`TOKENDEFRAG_STRUCTURED=1 go run ./bench -corpus extended -out extended-preview.md -json /dev/null`.

## Offline results

**These come from the mock model, not a real one.** The mock replays scripted
tool calls and reports usage the way prompt caching would (the longest byte
prefix shared with the previous request is a cache read, the rest a cache
write), so a shorter, stable request really is cheaper. That checks the
harness, the live rewriting path, recovery files, and the cache economics. It
says nothing about model quality.

### Five-task proxy run, December 27, 2026

`bin/tokendefrag eval run --mock --attempts 2` ran `json-report`, `long-session`,
`middle-record`, `noisy-build` and `quick-fix` twice per variant. This exercises the
proxy separately from the [native Bash hook](#native-bash-hook).

| Variant | Passed | Simulated prompt tokens | Simulated cost | Rewrites | Fallbacks |
|---|---:|---:|---:|---:|---:|
| Baseline | 10/10 | 50,664,847 | $7.3775 | 0 | 0 |
| TokenDefrag | 10/10 | 31,763,475 | $6.2891 | 124 | 0 |

The long-session task dominates these totals. The 14.8% simulated cost reduction depends
on this task mix and the mock's cache assumptions.

### Historical four-task run (v0.3.0)

| Task | Baseline pass | TokenDefrag pass | Baseline prompt tokens | TokenDefrag prompt tokens | Fewer prompt tokens | Lower simulated cost |
|---|---:|---:|---:|---:|---:|---:|
| `json-report` | 2/2 | 2/2 | 53,212 | 22,223 | 58.2% | 61.7% |
| `long-session` | 2/2 | 2/2 | 50,432,290 | 31,630,582 | 37.3% | 13.9% |
| `noisy-build` | 2/2 | 2/2 | 105,162 | 45,644 | 56.6% | 54.8% |
| `quick-fix` | 2/2 | 2/2 | 32,718 | 32,719 | ≈0% | ≈0% |
| **All** | **8/8** | **8/8** | **50,623,382** | **31,731,168** | **37.3%** | **14.7%** |

Run on the v0.3.0 code with `tokendefrag eval run --mock --attempts 2`.
Prompt tokens sum input, cache reads, and cache writes across every request;
the 120 rewritten requests had no fallbacks. Simulated cost at Sonnet 5.5 list
prices was $7.3278 for baseline and $6.2516 with TokenDefrag. The v0.3.0 eval
report mistakenly uses the estimated original cost for rewritten requests.
For this table, costs were summed directly from the run ledgers: `after_usd`
for records marked `live`, `before_usd` for the rest. Newer versions use this
accounting in the report and budget counter.

Two things the harness already showed:

- **A summary near the end of a session can cost more than it saves.** With a
  six-part version of `long-session`, the summary fired at the last prompts and
  the treatment cost 1.3% more: the one-time cache rebuild had too few later
  calls to repay it. The break-even check uses how long the session has run so
  far as its guess of how long it will continue, and that guess can be wrong.
- **Claude Code already shortens large shell output itself**, so with the real
  agent the output rules fire less than in the mock. Running the real agent is
  the only way to know what is left to save.

## Real-agent results

### 2026-12-04: Repeated native OpenCode noisy-build pair

OpenCode 2.4.4 used `deepseek-v4.1-flash` on OpenCode Go. We ran the repeatable
check below once in shadow and once in live mode, with fresh projects and the
same synthetic buried-diagnostic fixture. Both runs passed all checks: each
reported the diagnostic, changed only the intended setting, and ran the build
twice (one failure, one successful verification).

| Result | Shadow | Live |
|---|---:|---:|
| Model requests | 6 | 6 |
| Requests carrying the shortened log | 0 | 4 |
| First failed log on the wire | 37,931 bytes | 12,694 bytes |
| Prompt tokens | 73,259 | 52,735 |
| Of which cache reads | 57,600 | 33,280 |
| Cache-write tokens | 0 | 0 |
| Output tokens | 843 | 824 |
| Go allowance used (USD equivalent of plan allowance) | $0.00181648 | $0.00210749 |
| Pay-as-you-go charge | $0 | $0 |

Live mode sent **28.0% fewer prompt tokens** but used **16.0% more Go
allowance** in this pair. It sent 19,455 uncached prompt tokens versus 15,659
in shadow. This is why the benchmark reports provider allowance separately
from prompt size. There were no provider errors; the rolling dashboard stayed
at 0% at displayed precision.

### Re-run the native OpenCode noisy-build check

With OpenCode V2 and Python 3 installed, run `task eval-opencode` from a
checkout. Each variant starts with a fresh project and an isolated OpenCode
configuration. The check requires a shorter failed log on the wire in live
mode, the buried diagnostic and exit status to survive, and both variants to
fix the setting and run exactly one successful verification build.

The default provider is a scripted loopback mock. To try a hosted model with
no local inference, opt in to `deepseek-v4.1-flash` on OpenCode Go. Put your Go
key in an owner-only file and point the eval at it:

```sh
TOKENDEFRAG_EVAL_GO=1 TOKENDEFRAG_EVAL_GO_KEY_FILE=/path/to/go-key task eval-opencode
```

The hosted run uses one attempt per variant, starts only below 30% rolling
allowance, and stops above 60% or on provider refusal. An incomplete pair is
excluded from comparison. The key stays in the metering process; OpenCode only
receives a dummy key for the loopback proxy.

The JSON output reports each variant's checks, build and model request counts,
and the failed log size seen by the provider. The hosted run also reports
prompt and output tokens, cache reads and writes, Go allowance use, and any
pay-as-you-go charge separately.

### 2026-11-29: Native OpenCode noisy-build on OpenCode Go

OpenCode 2.4.2 used `deepseek-v4.1-flash` on OpenCode Go with TokenDefrag v0.5.0.
We ran one shadow attempt and one live attempt on a synthetic failed build. The
agent had to use the diagnostic buried in the log to fix one setting, verify the
build, and report the diagnostic reference ID. A loopback proxy recorded what
the native OpenCode plugin sent and the usage OpenCode Go returned.

| Result | Shadow | Live |
|---|---:|---:|
| Correct fix, passing build, and correct diagnostic ID | Yes | Yes |
| Build executions | 2 | 3 |
| Model requests | 7 | 7 |
| Requests carrying the shortened log | 0 | 5 |
| First failed log on the wire | 37,955 bytes | 12,710 bytes |
| Prompt tokens | 88,824 | 63,571 |
| Of which cache reads | 72,832 | 52,608 |
| Cache-write tokens | 0 | 0 |
| Output tokens | 1,314 | 1,142 |
| Go allowance used (USD equivalent of plan allowance) | $0.00204343 | $0.00149248 |
| Pay-as-you-go charge | $0 | $0 |

The failed log was **66.5% smaller** and retained the diagnostic and failed exit
status. Live used **28.4% fewer prompt tokens** and **27.0% less Go allowance** in
this pair, with no validation errors, recovery errors, or fallbacks. Both agents
solved the task, but their tool use differed: live ran one extra verification
build, and shadow created and removed a temporary file despite the instructions.
These are observations from one task and one pair. The allowance figures come
from per-request usage; the rolling dashboard stayed at 0% at displayed precision.

### 2026-11-28: Claude Code with a local model

Real Claude Code 2.1.304 against `qwen3-coder:30b` (32k context) in Ollama on an
Apple M2 Pro, two attempts per variant, cost simulated at Sonnet 5.5 prices
(see [local model mode](#local-model-mode)):

| Task | Baseline pass | TokenDefrag pass | Baseline cost | TokenDefrag cost | Rewritten requests |
|---|---:|---:|---:|---:|---:|
| `json-report` | 2/2 | 2/2 | $0.0540 | $0.0553 | 0 |
| `noisy-build` | 2/2 | 2/2 | $0.0780 | $0.0943 | 0 |
| `quick-fix` | 2/2 | 2/2 | $0.0554 | $0.0640 | 0 |

**TokenDefrag rewrote no request in any of these runs**, so both variants sent
the same kind of requests and the cost differences (up to 21% per task) are
purely the agent's run-to-run variance: the same model took 7 to 20 requests
for the same task. Two findings:

1. **Claude Code already keeps large tool output out of the context.** The JSON
   listing (about 100 KB) and the noisy build log never reached the
   conversation in full; the agent saw a preview and filtered with `grep` or
   `jq`. The prompt never grew past about 17k tokens, so the output rules had
   nothing to act on. On short Claude Code sessions, TokenDefrag correctly does
   nothing.
2. **Run-to-run variance is large.** A difference of 20% on one task with two
   attempts is noise. Measuring the savings that matter, on long sessions, needs
   many attempts per task.

What this run cannot show: old-turn summaries, the main saving on real long
sessions, need a context far beyond what a local model fits in 32 GB, so
`long-session` was skipped. That needs a hosted model, through
`TOKENDEFRAG_EVAL_API_KEY` or another Anthropic-compatible endpoint.

### 2026-11-28: OpenCode Go with Kimi K3: inconclusive

A first attempt at `long-session` through OpenCode Go (Claude Code, `kimi-k3`, 1M-token
context) **produced no result**. The first baseline run read five of nine file groups
(72 requests) and then the plan's 5-hour limit was reached: the gateway answered
`429 usage limit reached`, and every later run failed on its first request. A single
partial baseline run used the whole 5-hour allowance, which on Go is 20% of the monthly
allowance, so a full two-attempt, two-variant run of this task would need about four
times the monthly allowance on this model.

That run was first reported as a 96% saving, because the harness scored refused
requests as cheap failed runs. That was a harness bug and is fixed: a run whose requests
the model API refuses (429, 402, 401, 403) now stops the eval and is never scored.

### 2026-11-29: Claude Code on OpenCode Go with DeepSeek Flash

TokenDefrag v0.3.1 ran all four synthetic tasks against `deepseek-v4.1-flash` through
the Go gateway: one baseline and one live-mode attempt per task, using the default
summary thresholds. This tests the Claude Code proxy, not the native OpenCode plugin.

| Task | Baseline | Live mode | Requests (baseline / live) | Requests rewritten | Fallbacks |
|---|---|---|---:|---:|---:|
| `long-session` | Pass | Pass | 134 / 140 | 0 | 0 |
| `quick-fix` | Pass | Pass | 5 / 5 | 0 | 0 |
| `noisy-build` | Pass | Pass | 5 / 6 | 0 | 0 |
| `json-report` | Pass | Pass | 7 / 6 | 0 | 0 |

**No token or cost saving attributable to rewriting was observed.** The largest
reported prompt on the live `long-session` run was 165,811 tokens, below the
200,000-token warm summary threshold. On `noisy-build`, one proposed rewrite
was skipped because the actual model had no price in the pinned table.
In v0.3.1, `--simulate-as claude-sonnet-5-5` priced the comparison but did not
supply the live planner with a price for DeepSeek. No ledger recorded `invalid_rewrite` or
`recovery_write`. With no edits applied, these passes do not test summary quality.

During the suite the Go usage endpoint's rolling counter moved from 0% to 1%
(one percentage point). The weekly and monthly counters did not change at the
displayed precision. These are allowance readings, not dollar charges.

### 2026-11-29: Tuned 64k long-session pair

We repeated only `long-session` with `--threshold 64000 --attempts 1` and the
simulated-planner pricing fix from [PR #13](https://github.com/yuseferi/token-defrag/pull/13).
Claude Code used `deepseek-v4.1-flash` through OpenCode Go; `--simulate-as claude-sonnet-5-5`
provided the planning and reporting prices. This was a tuned run, separate from the default-settings suite.

| Result | Baseline | Live mode |
|---|---:|---:|
| Task check | Pass | Pass |
| Correct module-owner pairs in `SUMMARY.md` | 108/108 | 108/108 |
| Correct pairs from the first file group | 12/12 | 12/12 |
| Requests | 152 | 146 |
| Cumulative prompt tokens | 13,822,343 | 13,882,979 |
| Output tokens | 95,986 | 50,215 |
| Simulated cost | $3.8615 | $3.2782 |

**Zero rewrites or summaries were sent.** The live ledger recorded two
`invalid_rewrite` errors: local validation rejected the proposed edits, so the proxy
sent the originals. It also recorded one summary deferral at the cache break-even
check, no unpriced-model skips, no recovery-write errors, and no upstream fallbacks.
The ledger does not identify the specific validation check that failed.

Live mode used 0.4% more prompt tokens in this pair. Its 15.1% lower simulated
cost cannot be credited to TokenDefrag: the agent took different numbers of turns
and generated different amounts of output without receiving condensed context.
Both final files were correct, but neither tested recall after a summary. The Go
allowance readings moved from 1% to 3% rolling and 40% to 41% weekly; monthly
stayed at 20% at the displayed precision.

## Local model mode

`--simulate-as MODEL` uses the named price table entry both for rewrite planning
and for the simulated cost comparison. The wire request still names the actual
upstream model, and simulation does not change the normal live proxy or prices
used to guard real spend. An unknown simulation price is rejected before the run.

The flag runs real Claude Code against any Anthropic-compatible
backend that bills nothing, such as Ollama. Pass or fail is real: a real model
does the work. Cost is simulated: every request actually sent upstream is
priced at `MODEL`'s list prices as if prompt caching applied (tools, system, and
messages in prompt order; the prefix shared with the previous request is a
cache read), using the backend's own token counts. Both variants are priced the
same way, so the relative difference is meaningful; the dollar amounts are not
a bill.

Limits: a local context window (32k tokens fits a 30B model in 32 GB of memory)
is far below `long-session`'s needs, so that task is skipped; and a local model
is slower and less reliable than a hosted one, so expect more failures in both
variants and use more attempts.

## OpenCode Go and other gateways

Any Anthropic-compatible gateway works the same way. [OpenCode Go](https://opencode.ai/docs/console/go)
serves its models to Claude Code at `https://opencode.ai/inference/go/anthropic` with a Console
personal API key (`oc_sk_...`, sent as a bearer token). Go is a flat-rate plan, so price the
requests by simulation, and pick the cheapest model with a context window well above 200k
tokens so `long-session` can trigger old-turn summaries (a long-context task on a premium
model such as Kimi K3 used a whole 5-hour allowance in half a run):

```sh
export TOKENDEFRAG_EVAL_AUTH_TOKEN=oc_sk_...      # a key from a workspace with Go
tokendefrag eval run --agent claude --upstream https://opencode.ai/inference/go/anthropic \
  --model deepseek-v4.1-flash --simulate-as claude-sonnet-5-5 --attempts 1
```

Go's free models are not served to harnesses other than OpenCode, and runs count against the
plan's usage limits. For a model with a smaller context window, `--threshold` lowers the
context size at which old turns are summarized, so the mechanism can still be tested.

## Reading the results

- **Pass rates first.** A cheaper run that fails its check is not a saving.
- **A few attempts are noisy.** Differences of a few percent per task are
  within noise; use more attempts before drawing conclusions.
- **Fallbacks** count condensed requests the provider rejected; any non-zero
  number is a bug to report.
