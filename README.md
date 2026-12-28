<div align="center">

![TokenDefrag: less re-reading, more building. For long Claude Code CLI sessions, OpenCode and Pi.](docs/assets/hero.png)

**Take a break from Claude Code. Don't pay for the whole chat again.**

When you come back, Claude Code has to cache your entire conversation again. TokenDefrag shortens the
old part first, so you pay for less. Your recent work stays word for word.

```sh
brew install --cask yuseferi/tap/tokendefrag
tokendefrag estimate        # what you could save, from your own history: offline and read-only
tokendefrag claude --live   # use Claude Code as usual
```

**Runs on your computer** · **No telemetry** · **Keeps your Claude sign-in** · **Free and open source**

[![CI](https://github.com/yuseferi/token-defrag/actions/workflows/ci.yml/badge.svg)](https://github.com/yuseferi/token-defrag/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/yuseferi/token-defrag?color=69e5bd)](https://github.com/yuseferi/token-defrag/releases)
[![Coverage](https://codecov.io/gh/yuseferi/token-defrag/graph/badge.svg)](https://app.codecov.io/gh/yuseferi/token-defrag)
[![Go Reference](https://pkg.go.dev/badge/github.com/yuseferi/token-defrag.svg)](https://pkg.go.dev/github.com/yuseferi/token-defrag)
[![License: MIT](https://img.shields.io/badge/license-MIT-69e5bd)](LICENSE)
[![Claude Code live mode](https://img.shields.io/badge/Claude_Code-live_mode-6bb5ff)](#save-tokens-in-claude-code)

[What it saves](#what-can-it-save) · [Privacy](docs/privacy.md) · [Install](#quick-start) · [Dashboard](#local-dashboard) · [Claude Code](#save-tokens-in-claude-code) · [OpenCode](#reduce-token-cost-in-opencode) · [Results](#results)

</div>

---

## What can it save?

![Tokens sent with each request in the same 15-step Claude Code session. Without TokenDefrag the conversation grows to 149k tokens; with it, the size drops after breaks and ends at 40k. Across three runs, measured cost was 87% lower on Haiku 5.5, 48% lower at Sonnet 5.6 prices, and every code check passed.](docs/assets/long-session.png)

| Real Claude Code sessions, with and without | Cost saving | Code checks passed |
|---|---:|---:|
| 15 steps, four breaks, three runs on Haiku 5.5 | **86.7%** | 100% with and without |
| The same 15 steps at Sonnet 5.6 prices (calculated) | **48.2%** | – |
| 7 steps, two breaks, one run on Opus 5.6 | **33.6%** | 100% with and without |
| 7 steps, two breaks, three runs on Haiku 5.5 (earlier settings) | **24.6%** | 100% with and without |

The longer session saved so much on Haiku because Haiku costs five times more per token above 100,000
tokens, and only the run without TokenDefrag went past that. [Results and limits](#measured-with-real-claude-code)

Coming back after a break is expensive: Claude has to write the whole conversation to its cache
again. TokenDefrag summarizes older turns at that moment, so Claude rebuilds a shorter one.

| Setup | What it shortens | When it saves |
|---|---|---|
| **[Claude Code CLI with the proxy](#cli-proxy)** | Command output and older turns | Long sessions you return to after a break. Little or nothing without breaks |
| [OpenCode CLI or Desktop](#reduce-token-cost-in-opencode) | New command output only | Small, unless tools produce large results |

Check your own history before installing anything into your agent. It's offline and read-only:

```sh
tokendefrag estimate --since 30d
```

If **Old-turn summary** makes up most of the estimate, only the Claude CLI proxy can deliver that part.
In [one developer's history](#real-sessions-one-developer-30-days) the estimate for
Claude Code was 15.5%, and close to zero for short sessions.

## Quick start

```sh
brew install --cask yuseferi/tap/tokendefrag        # macOS, Homebrew
# or: curl -fsSL https://raw.githubusercontent.com/yuseferi/token-defrag/main/scripts/install.sh | sh
# or: go install github.com/yuseferi/token-defrag/cmd/tokendefrag@latest
```

### Updating

TokenDefrag doesn't update itself. `tokendefrag doctor --check-updates` tells you if a newer release exists.

```sh
brew update && brew upgrade --cask tokendefrag      # Homebrew; also updates an installed OpenCode plugin
```

For other installs, run the install command again, then `tokendefrag opencode refresh` if you use OpenCode.

### Local dashboard

`tokendefrag dashboard` (v0.13.0 or later) shows trends, recent activity and integration settings
in your browser. It runs on your computer only while the command is open. It reports savings;
it doesn't add any.

[![TokenDefrag dashboard with example data](docs/assets/dashboard.png)](docs/dashboard.md)

[Dashboard guide](docs/dashboard.md) · Screenshot uses example data.

### Save tokens in Claude Code

#### CLI proxy

**Start here to reduce cost.** The proxy is the main way to summarize older turns, and it also
reports provider usage. Live rewriting is opt-in, still experimental and can omit useful lines.

```sh
tokendefrag claude --live         # run Claude Code with rewriting enabled for this session
tokendefrag stats --since 1d     # see how many requests were sent condensed
```

To resume a session through the proxy, run `tokendefrag claude --live --continue`.

TokenDefrag summarizes older turns at your next prompt after the prompt cache has expired:
about an hour on a Claude subscription, or five minutes by default with an API key. If the API rejects a rewrite with a validation error, the proxy retries with the
original request. Short sessions and sessions without breaks see little change.

In `stats`, **Live** counts requests sent condensed and distinguishes new summaries from
requests that replay them. The prompt breakdown compares provider-reported uncached input,
cache reads, and cache writes with the estimated original. Dollar figures use list prices,
not your bill or plan allowance.

`tokendefrag live on` enables rewriting for future `tokendefrag claude` launches and the
OpenCode plugin. `tokendefrag live off` restores the shadow default. Claude Code running
through Bedrock or Vertex bypasses the proxy.

`tokendefrag claude --native --live` applies the same rules to one CLI session without a proxy.
It is experimental and needs v0.13.0 or later. [Setup and limitations](docs/commands.md#native-full-context-mode)

If you installed the Bash hook from v0.12.0 or v0.13.0, it no longer does anything. Remove it with
`tokendefrag claude uninstall-hooks`.

### Reduce token cost in OpenCode

Install or update the OpenCode V2 plugin to shorten large text results before the model reads them,
including when you use a provider such as Bedrock.

```sh
tokendefrag opencode install
tokendefrag live on                  # optional; also enables the Claude CLI proxy's live default
# Use OpenCode normally after its plugin reloads.
tokendefrag stats --since 1d
```

Live mode shortens fresh plain-text results and failed shell logs, preserving
the exit status, and replays those edits on later requests. Old-turn summaries, the larger part of
the estimated saving in long sessions, require the Claude CLI proxy. The plugin leaves conversation turns, reasoning,
and attachments alone. `stats` counts applied rewrites and approximate tokens removed, and
joins them to the usage OpenCode records locally.

Use `tokendefrag estimate --agent opencode --since 7d` to compare recorded input and cache costs
across similar sessions. Use `tokendefrag live off` to restore the shadow default or
`tokendefrag opencode uninstall` to remove the plugin.
If old context dominates in OpenCode, use its [built-in compaction](https://opencode.ai/docs/compaction)
or start a new session with `/new` for unrelated work.

#### OpenCode Desktop

**Tested in OpenCode Desktop on macOS** with the [same V2 plugin as the CLI](docs/eval.md#desktop-smoke-tests).
The plugin runs on the OpenCode server,
so there's no separate Desktop extension to install.

If Desktop and the CLI share the same local server configuration, install once with
`tokendefrag opencode install`. For a remote server, install TokenDefrag and the plugin
on that host under the account running OpenCode. [Check that Desktop sessions reach the plugin](plugins/opencode/README.md#opencode-desktop).

### Try shadow or live mode in Pi

Use Pi 1.7.0 and a TokenDefrag build that includes the experimental Pi launcher:

```sh
tokendefrag pi --shadow
tokendefrag pi --live
tokendefrag stats --since 1d
```

Shadow leaves requests unchanged and reports local estimates. Live is opt-in
and currently only rewrites supported plain-text tool results with Pi's
Anthropic provider. It can store original tool output locally for recovery.
Launch plain `pi` to opt out. See the [Pi extension guide](plugins/pi/README.md)
for version requirements and what the estimates cover.

### Structured tool output (opt-in)

![Three examples: 240 JSON records shrink from 5,014 to 1,698 estimated tokens, 120 grep matches from 1,803 to 846, and a second overlapping read from 1,113 to 606.](docs/assets/structured.gif)

Try the experimental rules separately or together:

```sh
TOKENDEFRAG_STRUCTURED=grep,overlap tokendefrag estimate --since 7d
TOKENDEFRAG_STRUCTURED=1 tokendefrag claude --live
```

`grep` lists repeated paths once. `overlap` references verified lines from a recent read.
`json` packs matching objects into columns and rows. `1` enables all three. Leave the
variable unset for the defaults. For OpenCode or Pi, set it before starting the host process.

The animation shows estimated tokens for individual test results, including recovery notes.
Keeping every JSON record can cost more than trimming away the middle. See the
[quality checks and workload comparison](docs/eval.md#structured-output-checks).

### Estimate Codex CLI and Pi sessions

Codex CLI and Pi get the same offline estimate, with no setup. Use **v0.8.0** or later for current
OpenAI model prices:

```sh
tokendefrag doctor                                  # shows which agent histories it found
tokendefrag estimate --agent codex --since 30d      # ~/.codex (or $CODEX_HOME)
tokendefrag estimate --agent pi --since 30d         # ~/.pi/agent
```

Use `--codex-home` or `--pi-dir` if your sessions live elsewhere, or plain `tokendefrag estimate` to
cover every agent it finds. The report is read-only and numeric. Models without a known price are
counted as unpriced and left out of the dollar totals. Codex support is estimate-only. For Pi runtime
support, see [Try shadow or live mode in Pi](#try-shadow-or-live-mode-in-pi).

## Results

Measured runs come first, then estimates. They answer different questions, so they are kept apart.

### Measured with real Claude Code

Claude Code did the same coding session in this repository with and without TokenDefrag. Cost savings use the list-price totals Claude Code reported.

**15 steps, four breaks, Haiku 5.5**

| Run | Cost saving | Same tokens at Sonnet prices | Fewer cache writes | Code checks passed |
|---|---:|---:|---:|---:|
| 1 | **86.9%** | 49.9% | 59.2% | 100% with and without |
| 2 | **85.5%** | 43.6% | 56.7% | 100% with and without |
| 3 | **87.7%** | 50.7% | 59.7% | 100% with and without |
| **All three** | **86.7%** | **48.2%** | **58.5%** | **100% with and without** |

**7 steps, two breaks, Opus 5.6**

| Run | Cost saving | Fewer cache writes | Fewer cache reads | Code checks passed |
|---|---:|---:|---:|---:|
| 1 | **33.6%** | 40.4% | 36.2% | 100% with and without |

This is a single run. Both sides cost about the same until the first break.

**7 steps, two breaks, Haiku 5.5.** These runs kept about twice as much recent work after a break as the current
default does.

| Run | Cost saving | Fewer cache writes | Fewer cache reads | Code checks passed |
|---|---:|---:|---:|---:|
| 1 | **27.5%** | 30.3% | 29.6% | 100% with and without |
| 2 | **19.5%** | 27.4% | 8.9% | 100% with and without |
| 3 | **26.5%** | 30.1% | 31.3% | 100% with and without |
| **All three** | **24.6%** | **29.3%** | **23.8%** | **100% with and without** |

- Both sessions use one repository and were built around breaks longer than the prompt cache, which was
  set to five minutes for the test. That is where TokenDefrag helps.
- Haiku costs five times more per token above 100,000 tokens. Only the long runs without TokenDefrag
  went past that, which is why their saving is so high. The Sonnet column has no such jump.
- TokenDefrag makes Claude forget some detail. In the long runs it made 21% more requests, partly to
  reread files. The savings above include that.
- Before this version, TokenDefrag also summarized while the cache was still warm. A real test of that
  cost **18% more**, so it now waits for the cache to expire.

[Method, token counts and the earlier losing run](docs/eval.md#claude-code-sessions-with-breaks)

### Real sessions: one developer, 30 days

`tokendefrag estimate` on one developer's own history, mostly OpenCode with some Claude Code. It's one
mix of work, not a sample of users. The estimate charges for rereading content that a summary removed.

| Session length | Share of spend | Estimated saving |
|---|---:|---:|
| 1-49 calls | 64.7% | 0.2% |
| 50-199 calls | 18.5% | 7.1% |
| 200+ calls | 16.8% | **41.1%** |

- **Claude Code: 15.5%** estimated overall.
- **OpenCode: 7.8%** estimated, but almost all of it would come from older-turn summaries, which the
  OpenCode plugin doesn't do yet. Most of it also came from one very long session.
- After a summary, 53.1% of later mentions of older names and files were still in context.
- `stats` compares provider-reported usage with an estimated original request. It doesn't report a bill
  or subscription allowance.

### Hosted OpenCode tests: small samples

In one [hosted OpenCode noisy-build test](docs/eval.md#2026-11-29-native-opencode-noisy-build-on-opencode-go),
TokenDefrag cut the failed log from **38.0 KB to 12.7 KB**, with **28.4% fewer prompt tokens**
and **27.0% less of the OpenCode Go plan allowance** over the whole task. Both runs found the buried diagnostic and
fixed the build; live mode ran one extra verification build. It is one task and one pair of runs.
A [repeat on the same kind of task](docs/eval.md#2026-12-04-repeated-native-opencode-noisy-build-pair)
used **28.0% fewer prompt tokens** with no extra builds, but **16.0% more Go allowance**.
Live mode sent more uncached input in the repeat. The shorter log is reproducible; allowance
savings varied across the two pairs.

### Benchmark and mock eval: controlled, reproducible

On the [offline benchmark](docs/benchmarks.md) of generated sessions, the estimate is **46.9% lower
API-equivalent cost** overall with every rule enabled, including the older-turn summaries that only the
Claude CLI proxy and `--native` mode apply. It ranges from 4.1% on quick fixes to 64.7% on API-heavy
workloads. These sessions are deliberately long and noisy, so expect less on your own work.

## The problem

Every turn of an agent session sends the conversation again. With prompt caching that
re-read is cheaper per token, but it happens on every call, and the conversation only grows.

![The re-reading tax: each call re-sends the whole conversation; TokenDefrag condenses old turns once](docs/assets/concept-rereading.png)

On the [reproducible benchmark corpus](docs/benchmarks.md), re-reading and rewriting the context
cache accounted for **91.7%** of modeled cost across 20 generated Claude Code sessions.
Run `tokendefrag estimate` to see the breakdown for your own history. It reads the last 30 days of
Claude Code transcripts and OpenCode's local database without modifying them. It also reads Codex CLI
rollouts and Pi sessions, offline and read-only. Codex is estimate-only. Pi supports
[experimental live rewriting on the Anthropic route](#try-shadow-or-live-mode-in-pi).

## Benchmarks

![Estimated saving by workload](docs/assets/benchmark.png)

The benchmark is a **reproducible set of generated sessions**: 20 in Claude Code style, 1,392 API
calls, built from a fixed seed with no real prompts or code. Anyone can regenerate it and get
the same numbers with `task bench`.

| Workload | What it simulates | Saving |
|---|---|---:|
| `quick-fix` | A few reads, one edit, one test run | 4.1% |
| `feature` | Read, edit, re-read, test, repeat | 13.3% |
| `debugging` | Long, noisy build and test logs | 31.5% |
| `api-research` | MCP and API tools returning pretty-printed JSON | 64.7% |
| `marathon` | An all-day refactor far past 200k tokens | 52.5% |
| **All** | | **46.9%** |

These generated sessions are deliberately rich in long sessions and noisy output, so they likely save
more than a typical month of real work; they exist to catch regressions and compare designs. Your own history is the test
that matters.

Full tables, per-rule breakdowns, and reproduction steps: **[docs/benchmarks.md](docs/benchmarks.md)**.

### Paired eval: with and without, same tasks

<div align="center">
<img src="docs/assets/proxy-demo.gif" alt="Claude Code proxy and OpenCode live sessions followed by TokenDefrag stats for condensed tool output" width="760">
<br>
<sub>Watch live mode shorten noisy build output and report the rewrites in <code>tokendefrag stats</code>. This demo uses a <a href="docs/eval.md#offline-results">scripted Claude Code eval</a> and an OpenCode session against a local mock model.</sub>
</div>

The paired eval runs the same tasks with and without request rewriting and compares token usage,
cost at list prices, and task pass rates. Run these commands from a checkout of this repository
so the eval can find `eval/tasks`. The mock model exercises the rewriting path for free; a hosted
model tests how the agent behaves with condensed context.

```sh
tokendefrag eval run --mock                     # free: the whole pipeline against a mock model
TOKENDEFRAG_EVAL_API_KEY=sk-ant-... tokendefrag eval run --budget 5 --yes   # real Claude Code, hard-capped
```

In the [five-task scripted proxy evaluation](docs/eval.md#offline-results), simulated prompt tokens
went from **50.7M to 31.8M**, with **14.8% lower simulated cost** and all 10 runs per variant
passing. The smaller cost reduction reflects prompt-cache pricing:
cached tokens are already cheaper, and rewriting old turns can require a cache rebuild.
See [the real-agent results](docs/eval.md#real-agent-results) for the hosted OpenCode pair and
earlier Claude Code runs, including when the proxy sent requests unchanged.

## How it works

The Claude Code proxy sees the whole conversation, so it can shorten tool output and also
summarize older turns and preserve recent work.

![Defragmenting a conversation: old turns become one summary, bulky output shrinks, recent work is kept](docs/assets/concept-defrag.png)

The catch is the prompt cache: it only hits on an identical prefix. Condensing differently on every
call would throw the cache away and cost more than it saves. TokenDefrag stores each rewrite and
replays it byte for byte, so the cache is rebuilt once and then stays warm on a shorter prefix.

![Rewrite once, replay forever: naive compression misses the cache every call; frozen rewrites hit it](docs/assets/concept-frozen.png)

Only adapters that see conversation history
can replay earlier edits or account for prompt caching.

![Claude Code CLI uses a local proxy. OpenCode CLI and Desktop share a server plugin. Pi uses an extension.](docs/assets/architecture.png)

[Editable diagram](docs/assets/architecture.excalidraw) · [Design notes](docs/design.md)

| | Claude Code proxy | OpenCode |
|---|---|---|
| How TokenDefrag sees requests | A loopback proxy via `ANTHROPIC_BASE_URL`, started by `tokendefrag claude` | A plugin on OpenCode's `context` hook |
| Providers | Anthropic API, Pro/Max logins, an existing gateway | Every OpenCode provider, including Bedrock, which a proxy cannot rewrite |
| Shadow mode | Byte-for-byte forwarding; usage read from the response | The plugin hands a copy to the engine and never waits |
| Live mode | Shortens tool results and older turns | Shortens fresh plain-text results and failed shell logs; replays frozen edits |
| Offline estimate | `~/.claude/projects` transcripts | OpenCode's local database |

The rules:

| Rule | What it does | When |
|---|---|---|
| **Old-turn summary** | Replaces older turns with a bounded extractive summary. Your first request and at least your last 2 prompts with their work stay verbatim. | At your next prompt after the prompt cache has expired, past 30k tokens |
| **Large-output trim** | Keeps the head, tail, detected diagnostics and outliers in repetitive progress logs over ~4k tokens. Useful lines can still be omitted. File reads are never shortened. | Fresh output, before the model reads it |
| **JSON minify** | Removes whitespace from pretty-printed JSON. Key order, escapes, and numbers stay byte for byte. | Fresh output |
| **Terminal noise** | Strips ANSI codes, keeps the final frame of progress bars, collapses repeated lines with a count. | Fresh output |
| **Exact duplicates** | A repeated Read, NotebookRead, Grep or Glob with identical arguments and text points to the earlier full result. | Fresh output, within ten assistant turns |
| **Stale reads, repeated searches** | An older read or search points to a newer successful result with identical text. | At a prompt, only if the history edit pays for itself |

Tool-output rules skip skill instructions, reads of `AGENTS.md`, `CLAUDE.md` and `SKILL.md`,
and direct reads of TokenDefrag recovery files. If the full result disappears from context,
TokenDefrag sends the duplicate in full again.

Three ideas make it safe and cheap:

1. **Rewrite once, replay forever.** Every rewrite is stored and replayed byte for byte on later
   calls, so the prompt cache stays warm.
2. **Lossless first.** JSON minification and noise stripping run before trimming, so more output
   reaches the model complete. Fresh output is rewritten before the model has seen it, which costs
   nothing in cache terms.
3. **History edits must pay for themselves.** Editing anything the model has already seen rebuilds
   the cache. Every such edit is checked against its break-even point first.

## Why trust the number

The independent [JetBrains study of RTK](https://blog.jetbrains.com/ai/2026/07/rtk-claude-code-token-savings/)
found that a tool's self-reported savings are a claim about its counterfactual, not your bill: a
shell-output compressor reported large savings and measured none. TokenDefrag is built around that
lesson.

- **The offline baseline uses recorded usage.** Each call is priced from its recorded input,
  output, cache reads, and cache writes. Raw tool output is never substituted for what the agent
  really sent.
- **Cache rebuilds are charged.** Every history edit pays to rewrite the cached conversation, and
  that cost is in the total. The estimator does report sessions that would get more expensive.
- **The rule rows add up.** Each call's net effect is split between the rules that shaped it, so
  "where the saving comes from" sums exactly to the total.
- **Summary recall is measured.** Every later reference to something a summary dropped counts as a
  hit (still in context) or a miss, so "without making it worse" is a number, not a promise.
- **Prices come from evidence.** Anthropic models and listed OpenAI models use a pinned table. Other OpenCode models (GLM,
  Kimi, GPT, DeepSeek) are priced by fitting OpenCode's own recorded per-call costs, accepted only
  on an exact fit; anything else stays unpriced and is never treated as free.
- **Two account types.** Results are computed for accounts that enforce the thinking-prefix check
  and for accounts that allow history edits.

What an offline estimate cannot know: whether the agent does the same work as well with a
condensed context. A [paired evaluation](docs/eval.md) records the outcome, tool calls, and
provider-reported usage for each run. The full method is in
**[docs/estimate-method.md](docs/estimate-method.md)**.

## How it compares

| | TokenDefrag | Shell-output hooks (RTK-style) | Cost viewers (ccusage, CodeBurn) |
|---|---|---|---|
| Shows where your spend went | Yes | No | Yes |
| Models cache-aware savings | Yes | No | No |
| Measures live without changing requests | Yes, shadow mode | No | No |
| Rewrites live requests to reduce tokens | Opt-in; support varies by harness | Shrinks shell output before it reaches the agent | No |
| Reproducible, free benchmark | Generated sessions and mock eval | No | n/a |

## Private by design

- **No telemetry or extra model calls.** The proxy uses the agent's configured upstream.
  Shadow mode forwards requests unchanged; live mode can condense them before forwarding.
- **Authentication stays with your agent.** The proxy forwards provider credentials unchanged.
  Bash output can contain secrets; review [local recovery storage](docs/privacy.md#what-tokendefrag-writes) before enabling live mode.
- **No content in reports or the ledger.** Sessions and projects get short SHA-256 pseudonyms.
  Live mode stores rewrites and recovery files locally with owner-only permissions.
- **Read-only.** Transcripts and databases are never modified.
- **Explicit cleanup.** `tokendefrag purge --yes` removes `~/.tokendefrag`.

Details: [docs/privacy.md](docs/privacy.md).

## Command reference

Release binaries cover macOS and Linux (arm64 and amd64). The install script verifies
`SHA256SUMS` and installs `tokendefrag` and its `tdf` alias into `~/.local/bin`. To build from
source with Go 1.27.4 or newer, run `go build -trimpath -o bin/tokendefrag ./cmd/tokendefrag`
or `task build` from the checkout.

| Command | Purpose |
|---|---|
| `tokendefrag dashboard [--port N] [--no-open]` | Start the [local dashboard](docs/dashboard.md); Ctrl+C stops it |
| `tokendefrag claude --native [--live] [args...]` | Experimental full-context mode for one CLI session, without a proxy |
| `tokendefrag estimate` | Replay past sessions offline and estimate the saving |
| `tokendefrag claude [--live\|--shadow] [args...]` | Run Claude Code through the local proxy (shadow unless live is on); the exit code passes through |
| `tokendefrag pi [--live\|--shadow] [args...]` | Run Pi with the bundled extension for this session; defaults to shadow |
| `tokendefrag claude doctor` / `uninstall-hooks` | Find or remove the old Bash hook, which no longer does anything |
| `tokendefrag live on \| off` | Enable rewriting for the Claude Code proxy and the OpenCode plugin, or return to shadow |
| `tokendefrag opencode install \| uninstall` | Add, update, or remove the OpenCode V2 plugin |
| `tokendefrag opencode refresh` | Update the plugin only if it is installed; the Homebrew cask runs this on upgrade |
| `tokendefrag stats [--since 7d] [--json]` | Shadow estimates and live rewrite counts, usage-based costs, and estimated savings |
| `tokendefrag off` / `on` | Bypass TokenDefrag, or restore global shadow mode |
| `tokendefrag doctor [--check-updates]` | Check transcript and database access and the price table. The flag also asks GitHub whether a newer release exists |
| `tokendefrag purge --yes` | Remove `~/.tokendefrag` |
| `tokendefrag eval run \| report` | Paired benchmark with and without TokenDefrag ([docs/eval.md](docs/eval.md)) |

| `estimate` flag | Default | Meaning |
|---|---|---|
| `--agent NAME` | `all` | `claude`, `opencode`, `codex`, `pi`, or `all` that exist |
| `--since DATE` | `30d` | `YYYY-MM-DD`, `Nd`, or `Nh`; `0d` disables the filter |
| `--project TEXT` | all | Project-directory substring; never printed |
| `--threshold N` | `0` | Also summarize while the cache is warm, past this many tokens. `0` waits until the cache expires |
| `--top N` | `8` | Largest sessions to list; `0` hides them |
| `--verbose` | off | Safety counters, inferred prices, cache-rebuild detail, assumptions |
| `--json` | off | Full `tokendefrag.estimate.v1` report |
| `--root PATH` | `~/.claude/projects` | Claude Code transcript file or folder |
| `--opencode-db PATH` | `~/.local/share/opencode/opencode.db` | OpenCode database |
| `--no-infer-prices` | off | Leave models outside the price table unpriced |
| `--prices PATH` | embedded | A local YAML price table |

All amounts are API-equivalent list prices in USD, not invoices or subscription bills.

## Roadmap

| Area | Available today | Next |
|---|---|---|
| **Offline estimates** | Claude Code, OpenCode, Codex CLI, and Pi | Keep usage parsing and price coverage current |
| **Claude Code CLI** | Local proxy with summaries and provider usage | Evaluate summary recall in long hosted sessions |
| **OpenCode CLI** | Shadow mode and live tool-output edits; a [hosted noisy-build test](docs/eval.md#2026-11-29-native-opencode-noisy-build-on-opencode-go) verified shorter logs | Compare more workloads before extending live edits to compaction |
| **[OpenCode Desktop](#opencode-desktop)** | [Local server plugin and live rewriting verified on macOS](docs/eval.md#desktop-smoke-tests) | Test remote server configurations |
| **Pi** | Experimental shadow mode and live text-tool edits on the Anthropic route | Verify dispatch and task outcomes in paired runs |

`estimate` and the OpenCode plugin add no network hop; `tokendefrag claude` adds one local hop
on `127.0.0.1`. The architecture is in [docs/design.md](docs/design.md).

## Credits

Third-party license notices are in [NOTICE](NOTICE).
**[CodeBurn](https://github.com/getagentseal/codeburn)** informed transcript parsing and pricing.
[docs/prior-art.md](docs/prior-art.md) explains why conversation-level rewrites need more than
a shell hook. TokenDefrag is independent and not affiliated with or endorsed by Anthropic or
OpenCode.

## Documentation

| Document | What it covers |
|---|---|
| [Benchmarks](docs/benchmarks.md) | Results on generated sessions, and performance |
| [Dashboard](docs/dashboard.md) | Setup, views and settings |
| [Command reference](docs/commands.md) | Commands, flags and advanced options |
| [Paired eval](docs/eval.md) | With-and-without runs on real tasks: method, tasks, results |
| [Estimate method](docs/estimate-method.md) | Formulas, cache accounting, OpenCode input, inferred prices, recall |
| [Architecture](docs/design.md) | Engine and adapters, proxy versus plugin, shadow and live pipelines |
| [Privacy](docs/privacy.md) | What is read, what is never printed or stored |
| [Prior art](docs/prior-art.md) | Implementation influences and RTK lessons |
| [OpenCode plugin](plugins/opencode/README.md) | Install, options, and live rewriting |
| [Contributing](CONTRIBUTING.md) | Setup, checks, benchmarks, fixtures, price updates |
| [Security](SECURITY.md) | Private vulnerability reporting, what counts as a security issue |
| [Code of conduct](CODE_OF_CONDUCT.md) | Contributor Covenant 2.1 |
| [Changelog](CHANGELOG.md) | User-visible changes |

## Contributing

```sh
task check        # vet, gofmt, race-enabled tests, build
task test-plugin  # OpenCode and Pi extension tests (needs bun)
task bench        # regenerate docs/benchmarks.md
```

Made-up test data, honest measurements, and new benchmark workloads are especially welcome. Never
attach private transcripts to issues. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE) © [Yusef Mohamadi](https://github.com/yuseferi). See [NOTICE](NOTICE) for adapted-work credits.

If TokenDefrag shows you something surprising about your own sessions, a star helps others find it.
