<div align="center">

![TokenDefrag supports Claude Code CLI, Claude Desktop local Code mode, OpenCode CLI and OpenCode Desktop.](docs/assets/hero.png)

**Send less repeated context from Claude Code and OpenCode.**<br>
TokenDefrag shortens noisy tool output, keeps diagnostics, and can summarize older turns in Claude Code.

**Runs locally.** Claude keeps its own sign-in with the native hook. The optional proxy forwards requests to your configured provider or gateway. [What stays local](docs/privacy.md)

[![CI](https://github.com/yuseferi/token-defrag/actions/workflows/ci.yml/badge.svg)](https://github.com/yuseferi/token-defrag/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/yuseferi/token-defrag?color=69e5bd)](https://github.com/yuseferi/token-defrag/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-69e5bd)](LICENSE)
[![Claude Code live mode](https://img.shields.io/badge/Claude_Code-live_mode-6bb5ff)](#save-tokens-in-claude-code)

**Claude Code:** proxy or native Bash hook · **OpenCode and Pi:** tool-output rewrites · opt-in live mode · no telemetry

[What it saves](#what-can-it-save) · [Install](#quick-start) · [Dashboard](#local-dashboard) · [Claude Code](#save-tokens-in-claude-code) · [OpenCode](#reduce-token-cost-in-opencode) · [Results](#results)

</div>

---

## What can it save?

Savings come mostly from **long Claude Code CLI sessions**, where older turns can be summarized.
Without summaries the effect on cost is usually small.

| Setup | What it shortens | Cost saving to expect |
|---|---|---|
| **[Claude Code CLI with the proxy](#cli-proxy)** | Tool output and older turns | The most, in long sessions. Little in short ones |
| [OpenCode CLI or Desktop](#reduce-token-cost-in-opencode) | New tool output only | Small, unless tools produce large results |
| [Claude Desktop, or the CLI with the Bash hook](#native-hook-for-claude-code-cli-and-desktop-experimental) | New Bash output only | Very small, unless sessions produce large logs |

Check your own history before installing anything into your agent. It's offline and read-only:

```sh
tokendefrag estimate --since 30d
```

If **Old-turn summary** makes up most of the estimate, only the Claude CLI proxy can deliver that part.
In [one developer's history](#real-sessions-one-developer-30-days) the estimate was 9.9% overall
and 0.2% for sessions under 50 calls.

![Set up Claude Desktop local Code mode and OpenCode Desktop, then see a simulated CLI test preserve diagnostic TD-4821.](docs/assets/demo.gif)

## Quick start

```sh
brew install --cask yuseferi/tap/tokendefrag        # macOS, Homebrew
# or: curl -fsSL https://raw.githubusercontent.com/yuseferi/token-defrag/main/scripts/install.sh | sh
# or: go install github.com/yuseferi/token-defrag/cmd/tokendefrag@latest
```

For an existing Homebrew installation, run `brew upgrade --cask tokendefrag`.
Check `tokendefrag version` for **0.12.0 or newer** to use the native Claude hook.

### Local dashboard

`tokendefrag dashboard` (v0.13.0 or later) shows trends, recent activity and integration settings
in your browser. It runs on your computer only while the command is open. It reports savings;
it doesn't add any.

[![TokenDefrag dashboard with synthetic example data](docs/assets/dashboard.png)](docs/dashboard.md)

[Dashboard guide](docs/dashboard.md) · Screenshot uses synthetic data.

### Save tokens in Claude Code

#### CLI proxy

**Start here to reduce cost.** The proxy is the main way to summarize older turns, and it also
reports provider usage. Its launcher disables the native hook in that session to avoid double
processing. Live rewriting is opt-in, still experimental and can omit useful lines.

```sh
tokendefrag claude --live         # run Claude Code with rewriting enabled for this session
tokendefrag stats --since 1d     # see how many requests were sent condensed
```

To resume a session through the proxy, run `tokendefrag claude --live --continue`.

TokenDefrag summarizes older turns when the expected savings justify rebuilding the prompt
cache. If the API rejects a rewrite with a validation error, the proxy retries with the
original request. Short or recently compacted sessions may see little change.

In `stats`, **Live** counts requests sent condensed and distinguishes new summaries from
requests that replay them. The prompt breakdown compares provider-reported uncached input,
cache reads, and cache writes with the estimated original. Dollar figures use list prices,
not your bill or plan allowance.

`tokendefrag live on` enables rewriting for future `tokendefrag claude` launches and the
OpenCode plugin. `tokendefrag live off` restores the shadow default. Claude Code running
through Bedrock or Vertex bypasses the proxy.

`tokendefrag claude --native --live` applies the same rules to one CLI session without a proxy.
It is experimental and needs v0.13.0 or later. [Setup and limitations](docs/commands.md#native-full-context-mode)

#### Native hook for Claude Code CLI and Desktop (experimental)

This shortens Bash output only, so expect little cost saving unless your sessions produce large
logs. To install it, use the [PostToolUse hook](https://code.claude.com/docs/en/hooks#posttooluse-decision-control).
It needs no shell alias, proxy or additional API key. To summarize older turns or see provider usage, use the [optional CLI proxy](#cli-proxy).

```sh
tokendefrag claude install-hooks          # install or reset to shadow
tokendefrag claude doctor                 # inspect user settings
```

Start `claude` normally or open **Claude Desktop → Code → Local**. Check `/hooks` in a new
session. The installer writes an absolute command path into `~/.claude/settings.json`
(or `$CLAUDE_CONFIG_DIR/settings.json`). Both clients must use the same settings directory.
It reformats JSON and preserves other hooks. Remove any manual TokenDefrag entries from
project settings first.

| Action | Command |
|---|---|
| Enable rewriting across projects | `tokendefrag claude install-hooks --live` |
| Return to shadow mode | `tokendefrag claude install-hooks` |
| Remove the hook | `tokendefrag claude uninstall-hooks` |

Start a new session after changes. `tokendefrag live on` and `live off` don't change the
hook's mode. `tokendefrag off` bypasses it; `tokendefrag on` resumes its installed mode.

Shadow leaves results unchanged. From v0.13.0, `tokendefrag stats` lists hook activity separately
from API requests. Live mode targets Bash stdout above
4,000 estimated tokens. It collapses repeated lines, cleans terminal noise or minifies JSON
before considering a trim. It keeps the beginning, end and detected diagnostics when trimming.
Replacements must save at least 25% of estimated stdout tokens. The hook saves the original
before replacing stdout and leaves stderr intact. Unknown response shapes and failed saves
leave the result unchanged. [Reproduce the CLI comparison](docs/eval.md#native-bash-hook).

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

![Three synthetic examples: 240 JSON records shrink from 5,014 to 1,698 estimated tokens, 120 grep matches from 1,803 to 846, and a second overlapping read from 1,113 to 606.](docs/assets/structured.gif)

Try the experimental rules separately or together:

```sh
TOKENDEFRAG_STRUCTURED=grep,overlap tokendefrag estimate --since 7d
TOKENDEFRAG_STRUCTURED=1 tokendefrag claude --live
```

`grep` lists repeated paths once. `overlap` references verified lines from a recent read.
`json` packs matching objects into columns and rows. `1` enables all three. Leave the
variable unset for the defaults. For OpenCode or Pi, set it before starting the host process.
The native Bash hook does not use these optional rules.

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

### Native Claude Code hook: one synthetic Bash log

![The mock provider received 20,311 tool-result characters at baseline and in shadow mode, and 471 through either the live hook or the live proxy.](docs/assets/hook-comparison.png)

We put a diagnostic between two runs of 420 repeated lines. Both live paths kept the diagnostic.
The hook also saved the original stdout for recovery. This measures characters in **one tool
result**. It doesn't establish prompt-token savings, subscription impact or model quality.
[Reproduce the comparison](docs/eval.md#native-bash-hook).

The numbers come from three different kinds of test. They answer different questions, so they are
kept apart here.

### Real sessions: one developer, 30 days

`tokendefrag estimate` on the author's own history: **1,212 sessions, 18,746 API calls, $1,134 at
list prices**, mostly OpenCode with some Claude Code. One developer's mix of work, not a sample of
users. Dollar figures are API-equivalent estimates, not invoices.

| Session length | Share of spend | Estimated saving |
|---|---:|---:|
| 1-49 calls | 43.8% | 0.2% |
| 50-199 calls | 26.0% | 7.3% |
| 200+ calls | 30.2% | **26.3%** |
| **All sessions** | 100% | **9.9%** ($112.69) |

- Short sessions are left alone; the saving is in the 15 sessions of 200+ calls, which were 30% of spend.
- Claude Code: **14.3%** estimated overall. OpenCode: **9.4%** estimated, but about a third of that comes
  from trimming tool output, which live mode does today. The rest is old-turn summaries, which OpenCode live mode does not do yet.
- Summary recall in this history was 84.8% of 7,037 later references still in context.
- For live Claude Code, `stats` prices provider-reported usage at list rates and compares it with an
  estimated original request. The comparison does not report a bill or subscription allowance.

### Hosted tests: real models, small samples

In one [hosted OpenCode noisy-build test](docs/eval.md#2026-11-29-native-opencode-noisy-build-on-opencode-go),
TokenDefrag cut the failed log from **38.0 KB to 12.7 KB**, with **28.4% fewer prompt tokens**
and **27.0% less of the OpenCode Go plan allowance** over the whole task. Both runs found the buried diagnostic and
fixed the build; live mode ran one extra verification build. It is one task and one pair of runs.
A [repeat on the same kind of task](docs/eval.md#2026-12-04-repeated-native-opencode-noisy-build-pair)
used **28.0% fewer prompt tokens** with no extra builds, but **16.0% more Go allowance**.
Live mode sent more uncached input in the repeat. The shorter log is reproducible; allowance
savings varied across the two pairs.
A hosted Claude Code long-session pair has not yet sent a condensed request, so it shows no saving either way.

### Synthetic benchmark and mock eval: controlled, reproducible

On the [offline synthetic benchmark](docs/benchmarks.md), the estimate is **46.5% lower API-equivalent
cost** overall with every rule enabled, including the old-turn summaries that only the Claude CLI proxy and
`--native` mode apply. It ranges from 4.1% on quick fixes to 64.7% on API-heavy workloads. In the Claude Code
[paired mock eval](docs/eval.md#offline-results), live mode rewrote 120 requests and sent
**37.3% fewer prompt tokens** with every task still passing. These use generated workloads that are
rich in long sessions and noisy output, plus simulated prices. They check the mechanism and compare
designs; the real-session table above is the better guide to what you will see.

## The problem

Every turn of an agent session sends the conversation again. With prompt caching that
re-read is cheaper per token, but it happens on every call, and the conversation only grows.

![The re-reading tax: each call re-sends the whole conversation; TokenDefrag condenses old turns once](docs/assets/concept-rereading.png)

On the [reproducible benchmark corpus](docs/benchmarks.md), re-reading and rewriting the context
cache accounted for **$108.73 of $118.57** in modeled cost across 20 synthetic Claude Code sessions.
Run `tokendefrag estimate` to see the breakdown for your own history. It reads the last 30 days of
Claude Code transcripts and OpenCode's local database without modifying them. It also reads Codex CLI
rollouts and Pi sessions, offline and read-only. Codex is estimate-only. Pi supports
[experimental live rewriting on the Anthropic route](#try-shadow-or-live-mode-in-pi).

## Benchmarks

![Estimated saving by workload](docs/assets/benchmark.png)

The benchmark is a **reproducible synthetic corpus**: 20 Claude Code-style sessions, 1,392 API
calls, generated from a fixed seed with no real prompts or code. Anyone can regenerate it and get
the same numbers with `task bench`.

| Workload | What it simulates | Saving |
|---|---|---:|
| `quick-fix` | A few reads, one edit, one test run | 4.1% |
| `feature` | Read, edit, re-read, test, repeat | 13.5% |
| `debugging` | Long, noisy build and test logs | 31.5% |
| `api-research` | MCP and API tools returning pretty-printed JSON | 64.7% |
| `marathon` | An all-day refactor far past 200k tokens | 51.7% |
| **All** | | **46.5%** |

The synthetic corpus is deliberately rich in long sessions and noisy output, so it likely saves
more than a typical month of real work; it exists to catch regressions and compare designs. Your own history is the test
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

The native hook sees a single Bash result. The Claude Code proxy sees the conversation,
so it can also summarize older turns and preserve recent work.

![Defragmenting a conversation: old turns become one summary, bulky output shrinks, recent work is kept](docs/assets/concept-defrag.png)

The catch is the prompt cache: it only hits on an identical prefix. Condensing differently on every
call would throw the cache away and cost more than it saves. TokenDefrag stores each rewrite and
replays it byte for byte, so the cache is rebuilt once and then stays warm on a shorter prefix.

![Rewrite once, replay forever: naive compression misses the cache every call; frozen rewrites hit it](docs/assets/concept-frozen.png)

The hook shares the proxy's output cleanup rules. Only adapters that see conversation history
can replay earlier edits or account for prompt caching.

![Claude Code uses a hook or proxy. OpenCode CLI and Desktop share a server plugin. Pi uses an extension.](docs/assets/architecture.png)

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
| **Old-turn summary** | Replaces older turns with a bounded extractive summary. Your first request and your last 3 prompts with their work stay verbatim. | At your next prompt, past 200k tokens, only if it pays for its cache rebuild |
| **Large-output trim** | Keeps the head, tail, detected diagnostics and outliers in repetitive progress logs over ~4k tokens. Useful lines can still be omitted. | Fresh output, before the model reads it |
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
| Reproducible, free benchmark | Synthetic corpus and mock eval | No | n/a |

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
| `tokendefrag claude install-hooks [--live]` | Add or update the native Bash hook for local Claude Code sessions |
| `tokendefrag claude doctor` / `uninstall-hooks` | Inspect or remove the managed hook |
| `tokendefrag live on \| off` | Enable rewriting for the Claude Code proxy and the OpenCode plugin, or return to shadow |
| `tokendefrag opencode install \| uninstall` | Add, update, or remove the OpenCode V2 plugin |
| `tokendefrag opencode refresh` | Update the plugin only if it is installed; the Homebrew cask runs this on upgrade |
| `tokendefrag stats [--since 7d] [--json]` | Shadow estimates and live rewrite counts, usage-based costs, and estimated savings |
| `tokendefrag off` / `on` | Bypass TokenDefrag, or restore global shadow mode and the hook's installed mode |
| `tokendefrag doctor` | Check transcript and database access and the price table |
| `tokendefrag purge --yes` | Remove `~/.tokendefrag` |
| `tokendefrag eval run \| report` | Paired benchmark with and without TokenDefrag ([docs/eval.md](docs/eval.md)) |

| `estimate` flag | Default | Meaning |
|---|---|---|
| `--agent NAME` | `all` | `claude`, `opencode`, `codex`, `pi`, or `all` that exist |
| `--since DATE` | `30d` | `YYYY-MM-DD`, `Nd`, or `Nh`; `0d` disables the filter |
| `--project TEXT` | all | Project-directory substring; never printed |
| `--threshold N` | `200000` | Context size that triggers the old-turn summary |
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
| **Claude Code CLI** | Native Bash hook or proxy with summaries and provider usage | Evaluate summary recall in long hosted sessions |
| **Claude Desktop** | [Local Code mode tested on macOS with a project hook](docs/eval.md#desktop-smoke-tests) | Verify user-level installation; no older-turn summaries, because plugins received no requests in our tests |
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
| [Benchmarks](docs/benchmarks.md) | Synthetic corpus results and performance |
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

Synthetic fixtures, honest measurements, and new benchmark workloads are especially welcome. Never
attach private transcripts to issues. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE) © [Yusef Mohamadi](https://github.com/yuseferi). See [NOTICE](NOTICE) for adapted-work credits.

If TokenDefrag shows you something surprising about your own sessions, a star helps others find it.
