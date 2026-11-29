<div align="center">

![TokenDefrag: less re-reading, more building](docs/assets/hero.png)

**Send fewer tokens in long Claude Code sessions.**<br>
TokenDefrag can condense old turns and bulky tool output before they reach the model.
Estimate potential savings offline for Claude Code and OpenCode.

[![CI](https://github.com/yuseferi/token-defrag/actions/workflows/ci.yml/badge.svg)](https://github.com/yuseferi/token-defrag/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/yuseferi/token-defrag?color=69e5bd)](https://github.com/yuseferi/token-defrag/releases)
[![Go version](https://img.shields.io/github/go-mod/go-version/yuseferi/token-defrag)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-69e5bd)](LICENSE)
[![Claude Code live mode](https://img.shields.io/badge/Claude_Code-live_beta-6bb5ff)](#save-tokens-in-claude-code)

**Claude Code:** opt-in live rewriting · **OpenCode:** offline estimates and shadow measurements, including Bedrock · one Go binary · no telemetry

[Install](#quick-start) · [Save in Claude Code](#save-tokens-in-claude-code) · [Save in OpenCode](#reduce-token-cost-in-opencode) · [Benchmarks](#benchmarks)

</div>

---

## Quick start

```sh
brew install --cask yuseferi/tap/tokendefrag        # macOS, Homebrew
# or: curl -fsSL https://raw.githubusercontent.com/yuseferi/token-defrag/main/scripts/install.sh | sh
# or: go install github.com/yuseferi/token-defrag/cmd/tokendefrag@latest
```

### Save tokens in Claude Code

Live mode is available starting with **v0.3.0**. Try it in one long debugging or refactoring session:

```sh
tokendefrag claude --live         # run Claude Code with rewriting enabled for this session
tokendefrag stats --since 1d     # see how many requests were sent condensed
```

TokenDefrag can shrink bulky tool output before the model reads it and summarize older turns
when the expected savings justify rebuilding the prompt cache. It keeps originals locally for
recovery. If the API rejects a rewrite with a validation error, the proxy retries with the
original request. Short sessions and requests Claude Code has already compacted may see little
or no change.

In `stats`, **Live** counts requests sent condensed. For priced requests, the cost uses the
provider's reported usage at list prices. The cost without TokenDefrag is estimated, so the
difference is an estimate rather than a measured reduction in your bill.

Use `tokendefrag live on` to enable rewriting for future `tokendefrag claude` launches.
`tokendefrag live off` restores the shadow default; `tokendefrag off` also bypasses live mode
in running sessions. Claude Code running through Bedrock or Vertex bypasses the proxy.

### Reduce token cost in OpenCode

TokenDefrag can show where your OpenCode sessions spend tokens and estimate savings, including on
Bedrock. Its OpenCode plugin runs in shadow mode, so reducing what reaches the model is still a
manual step.

```sh
tokendefrag estimate --agent opencode --since 7d  # find costly sessions and what drove the estimate
tokendefrag opencode install                     # optional: measure new requests in shadow mode
```

- **If tool output dominates:** ask OpenCode to search first and read only matching lines or files.
  For noisy tests, save the full log to a file and ask it to read the failure and nearby lines.
- **If old context dominates:** use OpenCode's **Compact session** action from the command palette
  when you still need to continue the same task. [Compaction](https://opencode.ai/docs/compaction)
  uses a summary call, so it works best when there are enough turns left to benefit from the
  shorter context. For unrelated work, start a new session with `/new`.

After a few comparable sessions, rerun the estimate and compare the input and cache costs.
If you installed the plugin, `tokendefrag stats --since 7d` also shows which rules would have
shortened new requests.

### What the benchmarks show

The [offline synthetic benchmark](docs/benchmarks.md) estimates **44.4% lower API-equivalent cost**
overall (**51.2%** in marathon sessions, **1.0%** in quick fixes). In the
[paired mock eval](docs/eval.md#offline-results), live mode rewrote 120 requests and sent
**37.3% fewer prompt tokens** across the same tasks. These are Claude Code results; they don't
measure realized OpenCode savings. Hosted long-session savings and task quality are
[still unverified](docs/eval.md#real-agent-results).

<div align="center">
<img src="docs/assets/demo.gif" alt="How to enable live rewriting in Claude Code and see condensed requests in stats" width="760">
<br>
<sub>Claude Code live-mode stats from the <a href="docs/eval.md#offline-results">synthetic noisy-build eval</a> with a mock model.</sub>
</div>

## The problem

Every turn of an agent session sends the conversation again. With prompt caching that
re-read is cheaper per token, but it happens on every call, and the conversation only grows.

![The re-reading tax: each call re-sends the whole conversation; TokenDefrag condenses old turns once](docs/assets/concept-rereading.png)

On the [reproducible benchmark corpus](docs/benchmarks.md), re-reading and rewriting the context
cache accounted for **$108.73 of $118.57** in modeled cost across 20 synthetic Claude Code sessions.
Run `tokendefrag estimate` to see the breakdown for your own history. It reads the last 30 days of
Claude Code transcripts and OpenCode's local database without modifying them.

## Benchmarks

![Estimated saving by workload](docs/assets/benchmark.png)

The benchmark is a **reproducible synthetic corpus**: 20 Claude Code-style sessions, 1,392 API
calls, generated from a fixed seed with no real prompts or code. Anyone can regenerate it and get
the same numbers with `task bench`.

| Workload | What it simulates | Saving |
|---|---|---:|
| `quick-fix` | A few reads, one edit, one test run | 1.0% |
| `feature` | Read, edit, re-read, test, repeat | 2.7% |
| `debugging` | Long, noisy build and test logs | 31.2% |
| `api-research` | MCP and API tools returning pretty-printed JSON | 62.3% |
| `marathon` | An all-day refactor far past 200k tokens | 51.2% |
| **All** | | **44.4%** |

The synthetic corpus is deliberately rich in long sessions and noisy output, so it likely saves
more than a typical month of real work; it exists to catch regressions and compare designs. Your own history is the test
that matters.

**Speed.** On the synthetic corpus the estimator runs about **9x faster than Lightfoot's** Python
estimator (1.0 s against 9.1 s) for nearly the same saving (44.4% against 47.3%; the gap is
explained in [docs/benchmarks.md](docs/benchmarks.md#compared-with-lightfoot)). Shadow planning
takes about a millisecond per request and runs off the request path.

Full tables, per-rule breakdowns, and reproduction steps: **[docs/benchmarks.md](docs/benchmarks.md)**.

### Paired eval: with and without, same tasks

The paired eval runs the same tasks with and without request rewriting and compares token usage,
cost at list prices, and task pass rates. Run these commands from a checkout of this repository
so the eval can find `eval/tasks`. The mock model exercises the rewriting path for free; a hosted
model tests how the agent behaves with condensed context.

```sh
tokendefrag eval run --mock                     # free: the whole pipeline against a mock model
TOKENDEFRAG_EVAL_API_KEY=sk-ant-... tokendefrag eval run --budget 5 --yes   # real Claude Code, hard-capped
```

Against the scripted mock, prompt tokens went from **50.6M to 31.7M**, with **14.7% lower simulated
cost** and all 8 runs per variant passing. The smaller cost reduction reflects prompt-cache pricing:
cached tokens are already cheaper, and rewriting old turns can require a cache rebuild.
With real Claude Code, the local-model run on short tasks and the hosted DeepSeek Flash run on
all four tasks (including `long-session`) passed in both variants. **Neither run rewrote a
request**, so neither demonstrates a saving or tests the quality of condensed context. The hosted
suite used one percentage point of the displayed OpenCode Go rolling allowance and had no
fallbacks, invalid rewrites, or recovery-write errors. See [the real-agent results](docs/eval.md#real-agent-results).

## How it works

TokenDefrag "defragments" the conversation: old turns collapse into one summary, bulky output
shrinks, and your recent work stays exactly as it was.

![Defragmenting a conversation: old turns become one summary, bulky output shrinks, recent work is kept](docs/assets/concept-defrag.png)

The catch is the prompt cache: it only hits on an identical prefix. Condensing differently on every
call would throw the cache away and cost more than it saves. TokenDefrag stores each rewrite and
replays it byte for byte, so the cache is rebuilt once and then stays warm on a shorter prefix.

![Rewrite once, replay forever: naive compression misses the cache every call; frozen rewrites hit it](docs/assets/concept-frozen.png)

One Go engine holds the rules, the frozen rewrites, and the cache accounting. Each agent gets a
thin adapter:

![One engine, two ways in: a loopback proxy for Claude Code, a plugin for OpenCode, a numbers-only ledger](docs/assets/architecture.png)


| | Claude Code | OpenCode |
|---|---|---|
| How TokenDefrag sees requests | A loopback proxy via `ANTHROPIC_BASE_URL`, started by `tokendefrag claude` | A plugin on OpenCode's `context` hook |
| Providers | Anthropic API, Pro/Max logins, an existing gateway | Every OpenCode provider, including Bedrock, which a proxy cannot rewrite |
| Shadow mode | Byte-for-byte forwarding; usage read from the response | The plugin hands a copy to the engine and never waits |
| Offline estimate | `~/.claude/projects` transcripts | OpenCode's local database |

The rules:

| Rule | What it does | When |
|---|---|---|
| **Old-turn summary** | Replaces older turns with a bounded extractive summary. Your first request and your last 3 prompts with their work stay verbatim. | At your next prompt, past 200k tokens, only if it pays for its cache rebuild |
| **Large-output trim** | Keeps the head, the tail, and every error line of output over ~4k tokens. | Fresh output, before the model reads it |
| **JSON minify** | Removes whitespace from pretty-printed JSON. Key order, escapes, and numbers stay byte for byte. | Fresh output |
| **Terminal noise** | Strips ANSI codes, keeps the final frame of progress bars, collapses repeated lines with a count. | Fresh output |
| **Stale reads, repeated searches** | Superseded file reads and identical searches become one-line pointers to the newer result. | At a prompt, only if the history edit pays for itself |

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
- **Prices come from evidence.** Anthropic models use a pinned table. Other OpenCode models (GLM,
  Kimi, GPT, DeepSeek) are priced by fitting OpenCode's own recorded per-call costs, accepted only
  on an exact fit; anything else stays unpriced and is never treated as free.
- **Two account types.** Results are computed for accounts that enforce the thinking-prefix check
  and for accounts that allow history edits.

What an offline estimate cannot know: whether the agent does the same work as well with a
condensed context. That needs a [paired evaluation](docs/eval.md), and long-session validation
with a hosted model is still pending. The full method is in
**[docs/estimate-method.md](docs/estimate-method.md)**.

## How it compares

| | TokenDefrag | [Lightfoot](https://github.com/miska-voutilainen/lightfoot) | Shell-output hooks (RTK-style) | Cost viewers (ccusage, CodeBurn) |
|---|---|---|---|---|
| Shows where your spend went | Yes | Yes | No | Yes |
| Models cache-aware savings | Yes | Yes | No | No |
| Measures live without changing requests | Yes, shadow mode | Yes, shadow mode | No | No |
| Rewrites live requests to reduce tokens | Experimental, opt-in for Claude Code | Yes, via a local proxy | Shrinks shell output before it reaches the agent | No |
| OpenCode | Estimate and shadow via a native plugin, any provider | Experimental, measure only | Varies | Varies |
| Summary recall | Yes | Yes | n/a | n/a |
| Prices non-Anthropic models | From the agent's recorded costs | Fallback table | n/a | Varies |
| Install | One static binary | Python 3.11+ | Varies | Node |
| Reports show project names | No, pseudonymous IDs | Yes | n/a | Varies |
| Reproducible, free benchmark | Yes, `task bench`, plus a paired eval with a free mock mode | Bench calls live model APIs | No | n/a |

TokenDefrag's estimator is adapted from Lightfoot (see [credits](#credits)).

## Private by design

- **No telemetry or extra model calls.** The proxy uses the agent's configured upstream.
  Shadow mode forwards requests unchanged; live mode can condense them before forwarding.
- **No credentials touched.** They pass through the proxy unchanged and are never read, stored, or
  logged. OpenCode's database is read only from its session and message tables.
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
| `tokendefrag estimate` | Replay past sessions offline and estimate the saving |
| `tokendefrag claude [--live\|--shadow] [args...]` | Run Claude Code through the local proxy (shadow unless live is on); the exit code passes through |
| `tokendefrag live on \| off` | Condense Claude Code requests (experimental), or only measure |
| `tokendefrag opencode install \| uninstall` | Add or remove the OpenCode shadow plugin |
| `tokendefrag stats [--since 7d] [--json]` | Shadow estimates and live rewrite counts, usage-based costs, and estimated savings |
| `tokendefrag off` / `on` | Bypass TokenDefrag immediately, or resume shadow mode |
| `tokendefrag doctor` | Check transcript and database access and the price table |
| `tokendefrag purge --yes` | Remove `~/.tokendefrag` |
| `tokendefrag eval run \| report` | Paired benchmark with and without TokenDefrag ([docs/eval.md](docs/eval.md)) |

| `estimate` flag | Default | Meaning |
|---|---|---|
| `--agent NAME` | `all` | `claude`, `opencode`, or `all` that exist |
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

| Phase | Scope | Status |
|---|---|---|
| **0** | Offline estimator for Claude Code and OpenCode, rules, summary recall, inferred prices, benchmark | **Done** |
| **1** | Shadow mode: Claude Code proxy, OpenCode plugin, `stats` | **Done** |
| **1b** | OpenCode `compaction` hook: supply the extractive summary and skip the summarization model call | Next |
| **2a** | `eval`: paired cost and pass-rate runs with Claude Code, live rewriting inside the eval sandbox, recovery files, fallback to the original | **Built**; real-model results pending |
| **2b** | Live rewriting for Claude Code (`tokendefrag live on`): saved state, fallback, measured stats | **Built, experimental**; real-model validation pending |
| **2c** | Live rewriting in the OpenCode plugin; OpenCode in the eval | Planned |

`estimate` and the OpenCode plugin add no network hop; `tokendefrag claude` adds one local hop
on `127.0.0.1`. The architecture is in [docs/design.md](docs/design.md).

## Credits

TokenDefrag's estimator adapts the design and parts of the code of
**[Lightfoot](https://github.com/miska-voutilainen/lightfoot)** (MIT), pinned to commit
`0763aa5cc0fa069205406fb3fdd64f2d53e26ebf`; its copyright is preserved in [NOTICE](NOTICE).
**[CodeBurn](https://github.com/getagentseal/codeburn)** informed transcript parsing and pricing.
[docs/prior-art.md](docs/prior-art.md) lists what was adopted, what changed, and why shell-only hook
mode was rejected. TokenDefrag is independent and not affiliated with or endorsed by Anthropic or
OpenCode.

## Documentation

| Document | What it covers |
|---|---|
| [Benchmarks](docs/benchmarks.md) | Synthetic corpus results, Lightfoot comparison, performance |
| [Paired eval](docs/eval.md) | With-and-without runs on real tasks: method, tasks, results |
| [Estimate method](docs/estimate-method.md) | Formulas, cache accounting, OpenCode input, inferred prices, recall |
| [Architecture](docs/design.md) | Engine and adapters, proxy versus plugin, shadow and live pipelines |
| [Privacy](docs/privacy.md) | What is read, what is never printed or stored |
| [Prior art](docs/prior-art.md) | Lightfoot and CodeBurn commits, adaptations, RTK lessons |
| [OpenCode plugin](plugins/opencode/README.md) | Install, options, how it stays out of the request path |
| [Contributing](CONTRIBUTING.md) | Setup, checks, benchmarks, fixtures, price updates |
| [Security](SECURITY.md) | Private vulnerability reporting, what counts as a security issue |
| [Code of conduct](CODE_OF_CONDUCT.md) | Contributor Covenant 2.1 |
| [Changelog](CHANGELOG.md) | User-visible changes |

## Contributing

```sh
task check        # vet, gofmt, race-enabled tests, build
task test-plugin  # OpenCode plugin tests (needs bun)
task bench        # regenerate docs/benchmarks.md
```

Synthetic fixtures, honest measurements, and new benchmark workloads are especially welcome. Never
attach private transcripts to issues. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE) © [Yusef Mohamadi](https://github.com/yuseferi). See [NOTICE](NOTICE) for adapted-work credits.

If TokenDefrag shows you something surprising about your own sessions, a star helps others find it.
