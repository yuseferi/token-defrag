# TokenDefrag design

Status: **offline estimates, shadow mode, and opt-in experimental live rewriting
for Claude Code, OpenCode and Pi.**

## Goals and non-goals

TokenDefrag aims to reduce the repeated context cost of long coding-agent
sessions while preserving task quality and the prompt cache. The targets are
**Claude Code**, **OpenCode** and **Pi**. Offline estimates also read Codex CLI sessions.

- `estimate` answers, offline: what would the rules have saved on the sessions
  already recorded?
- Shadow mode answers, live: what would they save on real requests, with what
  latency and summary recall, while changing nothing?
- Live mode applies rewrites before the agent sends a request.

## Architecture

The optional [dashboard](dashboard.md) uses an embedded frontend. Its Go server shares
the CLI's installation and mode-management services. It reads metrics independently of
the agent request path; agents never need the dashboard to be running.

```mermaid
flowchart LR
  Agents[Agent integrations] --> Ledger[(Local numeric ledgers)]
  Ledger --> Index[Incremental hourly index]
  Index --> Server[Loopback API]
  Browser[Embedded dashboard] <-->|Session key| Server
  Server --> Settings[Integration services]
  CLI[CLI] --> Settings
  Settings --> Config[(Modes and managed agent settings)]
  Config --> Agents
```

![Standard integrations for Claude Code, OpenCode and Pi](assets/architecture.png)

**OpenCode Desktop** uses the CLI's server-side `context` hook when its server loads
the V2 plugin. We [verified local sessions on macOS](eval.md#desktop-smoke-tests). See the [local and remote
setup guide](../plugins/opencode/README.md#opencode-desktop).

**Native Claude Code hook.** `claude-hook` reads one `PostToolUse` JSON event from stdin.
It accepts successful foreground Bash text responses with known metadata. Events over
2 MiB, stdout with more than 50,000 newlines, detected instruction and recovery reads,
and unknown result shapes pass through. Shadow reports estimates on stderr only.
Live mode uses `internal/rules.TrimStandalone` and saves the original stdout before
returning `updatedToolOutput`. It leaves stderr and metadata intact. It never sees the
full prompt, earlier messages, cache usage or the provider response. See the
[runtime comparison](eval.md#native-bash-hook) and [storage policy](privacy.md#what-tokendefrag-writes).

**Conversation adapters.** The proxy and OpenCode plugin use the request planner.
The proxy sets `TOKENDEFRAG_CLAUDE_PROXY=1` in its child environment to suppress the
native hook, even when the proxy runs in shadow mode.

| | Claude Code proxy | OpenCode |
|---|---|---|
| Hook point | Local reverse proxy via `ANTHROPIC_BASE_URL` | Plugin `context` hook, before the request is built for a provider |
| Providers covered | Anthropic API, subscriptions, existing gateways | Every OpenCode provider, including Bedrock |
| Usage for pricing | Read from the response stream | Not visible to the plugin; `estimate --agent opencode` prices from the database |
| Engine process | Inside `tokendefrag claude` | `tokendefrag engine --stdio`, a child of the plugin |
| Planning latency | Off the request path in shadow; synchronous in live | Asynchronous in shadow; bounded wait in live |

**Why a plugin for OpenCode, not a proxy.** OpenCode's V2 `context` hook edits
the provider-neutral messages of each outgoing call without touching stored
history, so one integration covers every provider. A proxy cannot do this for
Amazon Bedrock: Bedrock requests are signed with AWS SigV4 over the body, so a
proxy that changed the body would need the user's AWS credentials to re-sign
it. The plugin edits messages before signing. OpenCode's `compaction` hook can
also take an extractive summary as its result and skip the summarization model
call; that is a Phase 1b item.

**Native full-context experiment.** Claude's [mod API](https://code.claude.com/docs/en/plugins/mods/reference#fields-on-claude-codes-own-httpfetch-requests)
exposes the outbound body at `http.fetch`, while `turn.step` provides final usage.
The mod passes the body to a one-shot Go process. The engine plans edits, validates
tool pairing and stores recovery data before returning a candidate. The mod changes only
the body. On HTTP 400 or 422 after a rewrite it retries with the original and backs off.
It does not retry transport errors. A completed step invokes Go again to reconstruct the
plan and check its receipt before recording usage and persisting state. If the plan has
changed, the bridge skips the commit. This trades a second local process for no persistent
listener. A timeout or a failed commit can leave the request uncounted.

For supported window sizes, the native summary trigger is capped at 60% of the reported
model window and the target retained suffix at 30%. Minimum gain, protected prompts and
cache break-even checks still apply. Shadow mode estimates single steps from the previous
usage without persisting hypothetical edits. Live mode restores accepted edits across
steps. See [validation and limitations](eval.md#native-full-context-comparison).

**Why keep the proxy.** Some Claude builds, gateways and organization policies don't
expose engine requests to a mod. The standalone `PostToolUse` hook is limited to Bash.

## Language choice

**Go** is used for the CLI and estimator. It provides a single static binary,
straightforward macOS/Linux distribution, strong JSON/HTTP support for later
phases, property/race testing, and low operational overhead. It also matches the
project's preferred team language. The experimental mod keeps deterministic policy in Go
and uses a small JavaScript registration module for host events.

The only runtime library dependency is `gopkg.in/yaml.v3` for strict local price
table parsing. The estimator imports no HTTP client.

## Estimate pipeline

```text
~/.claude/projects/<project>/<session>.jsonl
                  |
                  v
       parent-UUID branch reconstruction
       streaming fragment normalization
                  |
                  v
      globally deduplicated response usage
                  |
        +---------+----------+
        |                    |
        v                    v
 recorded baseline     deterministic simulator
 input/output/cache    frozen results and prunes
        |                    |
        +---------+----------+
                  |
                  v
       pinned prices.yaml (embedded)
       before/after/rule/overhead report
```

The report is aggregate numeric data. Raw messages remain in process memory and
are discarded after each run. Session identity follows the pinned reference:
system/first-user identity within a transcript journal, with independent state
per journal. Cross-file continuity must not merge prunes whose original prefix
cannot be proven identical.

## Cache accounting

The baseline is never recomputed from message characters. It is the API usage
recorded for the original response. Message-derived reductions are approximate
and subtracted from those actual counts.

- A **fresh output trim** reduces the current call's cache writes.
- A **frozen replacement replay** reduces later cache reads, then writes if needed.
- A **history edit** retains at most the first prompt's stable floor and charges
  the edited suffix as a new cache write. The original call's 5m/1h write share
  is used. A later frozen replay gets the benefit.
- Each old-turn prune is only considered at a new user prompt, after the adjusted
  context passes the threshold. New prune boundaries and fingerprints always use
  **original request message coordinates**; frozen output rewrites are accounted
  separately. A newer prune replaces the previous frozen record and carries the
  cumulative reduction. Mixing transformed and original indices is forbidden.
- Thinking and redacted-thinking blocks are never edited client-side. Both account
  scenarios are simulated independently: permissive history edits, and enforcing
  accounts where old-turn prunes use documented `drop_block` behavior while
  smaller history edits before thinking are skipped.

See [estimate-method.md](estimate-method.md) for formulas and limitations.

## In-process mod versus proxy: historical Phase 1a decision

This earlier assessment predates the tested `http.fetch` bridge above. It describes
the `session.compact` approach, not the current native request implementation.

Research source: Claude Code's public early-access mod type declarations,
retrieved 2026-11-26 from
`https://raw.githubusercontent.com/anthropics/claude-code/main/mods/types/claude-code.d.ts`.
SHA-256 of the reviewed file:
`fd7438f7f59e094e7add9ea9f27c7fe7d7b713e3ca901dc065303db60771d223`.
The declarations describe the API as **early access** and subject to change.

The reviewed declarations confirm:

- `session.compact` receives `trigger`, optional `agentId`, `instructions`, and
  transcript `messages` with engine handles.
- A hook may pass altered messages to the native summarizer or return a complete
  `{ messages, tokensBefore?, tokensAfter?, usage? }` result of its own. It may
  also return `{ skip }`.
- `$.session.compact({ instructions })` can trigger a `plugin` compaction.
- `session.measure` observes context usage, cost, rate limits, and prompt-cache
  warmth, TTL, miss causes, and `recacheTokens` when available.
- `session.messages({ as: "api" })` can read the normalized Messages API form,
  including content blocks, separately from compact-hook input.
- A `precompute` result can be retained for a subsequent compaction if the
  conversation still matches.

The reviewed declarations expose cache recache information under
`session.measure`/`SessionPromptCache.recacheTokens`; they do **not** define a
separate `turn.recache` event in this snapshot. Design work must use the verified
surface rather than the earlier shorthand.

| Capability | In-process mod | Local proxy |
|---|---|---|
| Replace native compaction with extractive summary | Yes, by returning complete compacted messages | Yes, by editing outgoing requests |
| Avoid a separate summarization model request | Yes | Yes |
| CLI and mod-compatible desktop surface | Intended by the mod API; must be validated on supported versions | Depends on desktop gateway configuration; not assumed |
| Route no traffic through a new local HTTP hop | Yes | No; it adds a loopback hop to the request path |
| Per-request output trimming without compaction | **No general hook demonstrated by this review** | Yes |
| Stale-read stubbing at arbitrary turns | Only when a compaction is occurring; otherwise not established | Yes, at the next prompt |
| Exact response streaming, headers, wire fallback | Engine owns transport; no proxy SSE work | Must implement and test all of it |
| Other agents | Requires a separate plugin API per agent | Possible through each agent's documented gateway support |
| Works below Claude Code's required mod version | No | Potentially, subject to client configuration |

**Decision for the next phase:** prototype **Phase 1a as a shadow-first mod** for
supported Claude Code versions, because the compact hook covers the largest
intended history-condensation action without an additional credential route.
Do not claim that it covers every saving: output trimming and stale-result
rewrites outside compaction still need the proxy or another verified in-process
hook. Keep the proxy as the later cross-agent/per-request path.

Phase 1a must begin with a local plugin validation fixture, not live traffic. It must establish that returned messages preserve tool pairing, thinking
blocks, and the engine's message handles, and that a native compaction's avoided
model call is measured rather than double-counted.

## Desktop support

The official gateway documentation describes `ANTHROPIC_BASE_URL` and managed
provider policies, but does not justify a blanket claim that every desktop
session honors a developer-set local proxy environment variable. Desktop proxy
support is therefore **unverified** and is not promised.

The mod path is the preferred investigation for desktop because it is a plugin
surface rather than a network route. Actual CLI and desktop compatibility still
requires a version-pinned smoke test before support is documented as working.

## Shadow pipeline (implemented)

```text
Claude Code -> 127.0.0.1 proxy -> forwarded byte for byte -> Anthropic / gateway
                  |                                   |
                  +-- copy of body --> engine.Plan     +-- usage fields --> engine.Complete
                                                                              |
OpenCode context hook -- copy of messages --> engine (stdio) -----------------+--> ledger.jsonl
```

- Requests and responses are never modified, delayed, or blocked by the engine.
  Any parse failure or panic drops only the measurement.
- Only `POST .../v1/messages` is planned; `count_tokens` and everything else is
  forwarded without inspection.
- Running proxies and plugins recheck `tokendefrag off` within one second.
- Shadow plans use the conservative scenario (thinking-prefix enforced).
- Frozen rewrite state lives in memory for the life of the proxy or plugin.

## Live mode

Live mode runs in the paired eval's per-run sandboxes and, opt-in, in everyday
Claude Code and OpenCode sessions. `tokendefrag live on` enables both.
`tokendefrag claude --live` also opts in for one Claude Code session.

### Claude Code proxy

1. Replay stored rewrites, then plan new ones, as shadow does, but with
   `StripThinking` on: a summary removes the signed thinking blocks from the
   completed turns it keeps, because they are bound to history that no longer
   exists, and older history is not edited when thinking blocks follow it.
2. Validate the transformed request: supported roles and system-message
   placement, nonempty turns, and tool-call/result pairing. On any failure send the
   original, and forget what the plan created so the frozen state only ever
   holds what the model has seen.
3. Store every condensed original under `~/.tokendefrag/condensed/` and
   `history/` before referencing it.
4. Rebuild the body: only the `messages` array is replaced. A message the rules
   did not edit keeps its original bytes; every other byte of the request,
   system prompt and tools included, is copied.
5. If the provider answers 400, 413, or 422, send the original. The rejected
   plan's rewrites are rolled back (`Session.Mark`/`Rollback`), and the
   conversation backs off: first it only replays what was already accepted,
   and after a rejection of such a replay it sends requests unchanged.
6. Persist frozen state per conversation under `state/` (atomically, owner-only)
   so a restart replays the same bytes and the cache stays warm. Shadow and live
   state never share a conversation.
7. `stats` prices a live request from the usage the provider reported and
   compares it with a modelled baseline (what the original prompt would have
   cost given how much the cache already held). The baseline is an estimate.

Trailing `system` messages do not hide the user prompt or fresh tool result
immediately before them. A summary retains persistent `system` messages from
the removed turns in their original order, in a system section before the
summary. It skips summarizing that span if it would move a turn-scoped system
message and change when it expires.

### OpenCode plugin

The `context` hook requests edits over stdio and applies them as a batch to
plain-text tool results or the log part of a failed shell result. The exit
status stays in its own part. The engine only creates edits to fresh results,
so it does not introduce old-turn summaries or edits to an already-cached prefix.
The plugin verifies tool IDs and shape and acknowledges applied edits before
the engine freezes them for replay. An unavailable engine, a missing recovery
file, or an invalid or late reply leaves the request unchanged. This hook
cannot confirm provider acceptance or measure billed usage.

## Storage

Shadow mode writes only `~/.tokendefrag/mode` and the numeric
`~/.tokendefrag/stats/ledger.jsonl` (see [privacy.md](privacy.md)).
`tokendefrag purge --yes` removes `~/.tokendefrag`; transcripts are never
deleted.

Live mode adds:

- `~/.tokendefrag/state/`: one owner-only file per conversation with its frozen rewrites and summaries.
- `~/.tokendefrag/condensed/`: original tool outputs for local recovery.
- `~/.tokendefrag/history/`: full old turns referenced by summaries.

Files untouched for 30 days are removed when either live-capable adapter's
engine starts. The estimator creates none of these locations.

## Failure modes and safety

- Malformed transcript: skip or count, never print its content.
- Unknown model price: count unpriced calls and exclude their dollar values.
- Fingerprint mismatch: do not replay the stored transformation.
- Thinking after an edit: small edits skip in the enforcing scenario; pruning models the documented `drop_block` trade-off.
- Prune outside a new user prompt: forbidden.
- Overlapping prune and output savings: count the prune's cumulative reduction plus only output rewrites whose tool result survives its boundary.
- Unavailable price table or transcript root: fail with a safe generic error.
- Proxy or plugin failure: the request goes out unchanged; the ledger records an error code.
- `shadow off` (live rewriting) and `eval` exit without doing anything.

## Verification path

| Claim | Evidence | Limit |
|---|---|---|
| Pricing formula and TTL split | Hand-calculated unit goldens | Does not verify provider invoices |
| Frozen replay and prompt-only pruning | Deterministic rule tests and fixtures | Does not prove task quality |
| Thinking preservation | Signature-preserving tests | No live API claim |
| Cache rewrite is charged | Golden counterfactual with immediate negative saving | Actual cache boundaries can differ |
| CLI runs offline on real transcripts | Local execution, output-only inspection | Parser format can evolve |
| No private report content | Privacy tests and pseudonymous schema | Raw process memory is not independently audited |
| Release portability | Cross-compilation and CI matrix | CI workflow has not yet run remotely |
