# How `estimate` works

`tokendefrag estimate` is a counterfactual model over recorded Claude Code
transcripts. It does not ask a model to repeat the work and it cannot establish
that task quality is unchanged. It provides a conservative cost hypothesis for a
later shadow run and paired eval.

## Inputs

For every assistant response, the reader reconstructs the parent-UUID chain that
preceded it. Same-role streaming fragments are joined. Response message IDs are
deduplicated across resumed files. The call's `message.usage` supplies:

- `input_tokens` (uncached input)
- `output_tokens`
- `cache_read_input_tokens`
- `cache_creation.ephemeral_5m_input_tokens`
- `cache_creation.ephemeral_1h_input_tokens`

The legacy aggregate cache-write count is treated as five-minute writes when the
split is absent. Output is not included in prompt size.

### OpenCode

OpenCode keeps sessions in a local SQLite database. Each `assistant` row in
`session_message` is one model call with `tokens.input`, `tokens.output`,
`tokens.reasoning`, `tokens.cache.read`, `tokens.cache.write`, and the `cost`
OpenCode recorded. The request history before it is rebuilt from the earlier
rows of the session, in `seq` order:

- `user` rows become user text; `synthetic` and `system` rows become
  `<system-reminder>` text, so they never count as a new prompt.
- An assistant row's `reasoning`, `text`, and `tool` parts become thinking, text,
  and `tool_use` blocks; each tool part's output becomes a `tool_result` in the
  next user turn, marked as an error when the tool failed.
- A `compaction` row resets the history to its summary and recent turns, as
  OpenCode does.

Reasoning tokens are billed as output. OpenCode records no cache-write lifetime,
so writes are priced as five-minute writes. Tool names follow OpenCode's own
(`read`, `grep`, `glob`, `bash`, `edit`, with `filePath` or `path` inputs).

### Prices inferred from recorded costs

Many OpenCode models (GLM, Kimi, GPT, DeepSeek, through Bedrock, gateways, or
directly) are not in the pinned Anthropic table. For each such model with at
least 20 calls, TokenDefrag fits

```text
cost = input*I + output*O + cache_read*R + cache_write*W
```

by least squares over the calls OpenCode recorded, and accepts the fit only
when every rate is non-negative and the root-mean-square error is within 2% of
the mean call cost. Tiered or changing prices fail that test and stay unpriced.
A model that never wrote to the cache gets `W = I`: providers with automatic
caching charge an uncached prefix as ordinary input. The pinned table always
wins, inferred prices are listed under `--verbose` and in JSON, and
`--no-infer-prices` turns this off. When a provider prices linearly, the fit is
exact and recovers details such as a regional premium over global endpoints.

## Baseline price

For a model with prices per million tokens `I`, `O`, `R`, write multipliers `W5`
and `W1`, and recorded usage `i`, `o`, `r`, `w5`, `w1`:

```text
before = (I*i + O*o + R*r + I*W5*w5 + I*W1*w1) / 1,000,000
```

The table supplies explicit cache-read prices, including models with nonstandard
cache multipliers. Cache write multipliers are global for the provider. Haiku
5.5's documented over-100k-prompt tier replaces the relevant input/output/read
rates for that call.

Unknown model IDs are **unpriced**, not free and not assigned another model's
price. Their calls are counted and excluded from all dollar totals.

## Rules simulated

1. **Old-turn summary.** At a new user prompt past the configured threshold,
   replace an older safe span with a bounded extractive summary. The first prompt
   and recent prompts/work are preserved. A prune never begins during an open
   tool loop.
2. **Stale reads and repeated searches.** Superseded reads and identical repeated
   search inputs become short pointers to the retained newer result.
3. **Large outputs.** Output over 4,000 approximate tokens keeps its head, tail,
   and error lines with context. Fresh unseen output reduces a cache write;
   historical output is batched at a new prompt.
4. **JSON minify.** A fresh tool result that is entirely pretty-printed JSON is
   compacted with Go's `json.Compact`: key order, string escapes, and numbers are
   kept byte for byte; only whitespace between tokens goes. If the minified
   document is still larger than the large-output threshold, it stays
   pretty-printed so rule 3 can keep its head, tail, and error lines.
5. **Terminal noise.** A fresh tool result loses ANSI escape sequences, keeps
   only the final state of carriage-return redraws (progress bars), and runs of
   three or more identical lines become one line plus a
   `[TokenDefrag: previous line repeated N more times]` marker.

Rules 4 and 5 run before rule 3 and only on output the model has not seen yet,
so they never invalidate a cached prefix. They need at least 50 approximate
tokens of gain (`lossless_min_tokens`) and skip results that contain images. When
both a lossless rule and a trim shape one result, each is credited with the
tokens it removed.

### History-edit gate

Rewriting older tool results (stale reads, repeated searches, old large outputs)
invalidates the cached conversation after the system floor, so that call writes
the whole history once instead of reading it. With history `H` above the floor,
batch saving `S`, read multiplier `r`, and write multiplier `w`:

```text
one-time cost  = w*(H - S) - r*H
per-call gain  = r*S
break-even     = one-time cost / per-call gain
```

The batch is applied only when the session has already run at least
`prune_safety_factor` times the break-even number of calls (the same heuristic
the prune uses: a session that has been long tends to keep going), or when the
cache is cold anyway. Without this gate, history edits on warm caches cost more
than they saved on long synthetic sessions.

Each stored replacement is keyed by tool-call ID and original-content hash.
Prunes are keyed by boundary and structural prefix fingerprint. New boundaries
are always chosen in **original request message coordinates**, before the stored
prune is applied. Boundary selection and the dropped-token estimate use the raw
request messages; frozen output replacements are then applied to the transformed
messages that receive the summary. A newer prune replaces the previous record
with its cumulative reduction. Frozen output savings count only for tool results
that survive the active prune boundary, so a removed result cannot be saved twice.
At most one history-rewrite candidate is selected for each tool result. Within a
conversation, matching transformations replay byte-identically.

An already-pruned resumed request retains its existing summary. Its retained
structural prefix is checked while new turns may extend it; original raw-message
boundaries are never reapplied to that shorter request. Because recorded usage
already reflects that shorter prompt, the old-turn reduction is not subtracted
again on this path.

Approximate message sizing counts text, thinking, tool inputs, tool results, and
images. Tool-input JSON is sized without Go's default HTML escaping; reconstructed
map keys are sorted for deterministic estimates, not to recover the original JSON
key order. Structured tool results count every text item and use image dimensions,
rather than treating base64 data as ordinary text. Unknown image dimensions use a
1,600-token fallback; estimated image cost is capped at 12,000 tokens.

Both account scenarios are simulated independently. Smaller history edits before
thinking are skipped in the enforcing scenario. Old-turn pruning uses the
officially documented `thinking.block_binding.prefix_mismatch_behavior =
"drop_block"` model: the API discards reasoning invalidated by the history edit,
while TokenDefrag does not modify the signed blocks client-side. The estimator
does not simulate the optional API-signed compaction feature.

## Counterfactual cache model

Define recorded prompt tokens `P = i + w5 + w1 + r`, approximate reduction `S`,
and new prompt `P' = max(0, P-S)`.

### Fresh trim

The original prefix is unchanged. Reduce cache writes by the fresh reduction,
capped at zero; recorded cache reads stay unchanged.

### Frozen replay

Reduce cache reads by the previously stored reduction, then reduce writes if any
remainder exists. Output usage stays unchanged.

### New history edit or prune

This is deliberately conservative. Only `F`, the first recorded prompt's stable
floor, may remain cached:

```text
input' = min(i, P')
read'  = min(r, F)
write' = max(0, P' - input' - read')
```

`write'` is split using the original call's ratio of one-hour to total writes.
When there were no original writes, five-minute writes are used. The new cache
write can make the **current** call more expensive than baseline; later calls
must repay it through smaller frozen reads.

This model intentionally sacrifices possible retained cache segments for a
simple auditable upper bound on rewrite overhead. It does not claim to reproduce
the provider's exact cache-breakpoint decisions.

## Summary recall

An extractive summary is cheap, but it can drop something the agent needs
later. When a summary is created, every file path and distinctive identifier
(snake_case or camelCase, six characters or more) in the dropped turns is
classified as **covered** (still present in the summary or the kept turns) or
**lost** (only in the dropped turns). Every later user prompt, assistant reply,
and tool-call input is scanned once; each reference to a covered name is a hit,
each reference to a lost name a miss.

```text
summary recall = hits / (hits + misses)
```

Tool results are not scanned: output that happens to mention a name is not the
agent asking for it. A miss suggests, but does not prove, that condensed detail
was needed; the agent may have found it again by itself. Recall is a guide for
improving the summary and a gate for live mode, not a quality measurement.

## Rule attribution and totals

`net_savings_usd` (the text report's "Net saving") splits every call's net
effect, `before - after`, between the rules that shaped that call in proportion
to the approximate tokens each removed. It includes frozen replays on later
calls and one-time cache rebuilds, so the rule rows add up exactly to the total
saving. It is an accounting split, not a causal claim.

For each newly fired rule, the engine also reprices the call with that rule excluded.
The difference from the full transformed call is its gross immediate avoided
cost (`avoided_cost_usd`, shown with `--verbose`). It may be negative on a
history-rewrite call. Frozen-replay savings appear in subsequent calls' total
before/after cost.

`cache_rewrite_overhead_usd` is a diagnostic decomposition over only calls with
new history edits: baseline plus gross rule effects minus the modeled delta.
Fresh trim write reductions are not mislabeled as negative rewrite overhead.
The full report contains independent `enforcing_thinking_prefix` and
`allows_edits` scenarios, each with its own frozen rewrite state.
The authoritative number is always:

```text
net saving = sum(before) - sum(after)
```

Do not add the gross rule rows and the overhead line to the net total; they
explain it, but rule interactions and later frozen replays mean they are not a
second independent total. Use `net_savings_usd` for a split that adds up.

## What is not counted

- No model-written summary request is made or charged.
- No raw tool output is treated as the original bill. Recorded usage already
  reflects whatever truncation the agent applied.
- No presumed improvement in latency, quality, or task success is monetized.
- No server-tool fees, fast mode, batch discount, geography premium, negotiated
  discount, or subscription invoice is inferred.

## Important limits

Message-derived reductions use approximately four Unicode characters per token.
The trigger uses adjusted API-reported prompt usage, not this approximation
alone. The first prompt is only an approximation of the unchanged system/tools
floor because transcripts omit parts of the exact wire request.

The trigger for each request uses the previous **counterfactual transformed**
prompt size. After a prune, subsequent requests therefore evaluate their actual
smaller context rather than the original full history.

The Phase 0 reference comparison on 2026-11-27 matched Lightfoot's prune/no-prune
decision on all 1,188 shared response IDs, including all nine prune boundaries.
It did **not** establish numerical parity: dropped-token estimates, replay
amounts, and some output rewrites still differ, and the projects use
independently pinned price tables. JSON minification and terminal-noise rules
were added afterwards; they differ from Lightfoot's in ordering (TokenDefrag
collapses repeats before deciding to trim) and in the history-edit gate. See
[benchmarks.md](benchmarks.md) for a side-by-side run on the synthetic corpus;
neither percentage should be substituted for the other.

Most importantly, output and future agent behavior are held constant. A real
agent might re-read condensed content, take more turns, or solve a task
differently. This is why a dollar estimate is not a promised saving. Shadow mode
should next measure actual live usage without changing it, followed by a paired
quality/cost eval before live mode is approved.

## Benchmark corpus

[`internal/synth`](../internal/synth/synth.go) generates a reproducible set of
Claude Code-style transcripts (quick fixes, feature work, noisy debugging,
JSON-heavy API work, and day-long marathons). Usage numbers follow Claude Code's
prefix caching with one-hour writes, a cold cache after idle gaps, and shell
output capped at 30,000 characters. `make bench` regenerates
[benchmarks.md](benchmarks.md); a test checks that the corpus keeps exercising
every rule and that per-rule savings add up.

## Reproduce the fixture

```sh
tokendefrag estimate --root testdata/projects --since 0d
tokendefrag estimate --root testdata/projects --since 0d --json
```

`0d` means no date filter. The three synthetic Opus 5.5 calls have a baseline of
**$0.175**: input $0.012, output $0.018, five-minute writes $0.085, and cache
reads $0.060. The test suite checks the arithmetic independently of this example.
