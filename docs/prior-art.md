# Prior art and provenance

Research for this document was performed on 2026-11-26. TokenDefrag is an
independent implementation; no prior project's name, logo, or product wording is
used as TokenDefrag branding.

## Lightfoot

- Repository: https://github.com/miska-voutilainen/lightfoot
- License: MIT, copyright (c) 2026 Miska
- **Exact commit studied:** `0763aa5cc0fa069205406fb3fdd64f2d53e26ebf`
- Commit date: 2026-11-01T17:50:33+02:00
- Commit subject: `Merge branch 'feat/grok-build'`

The local source review covered `lightfoot/estimate.py`, `ingest.py`, `prune.py`,
`transform.py`, `text.py`, `pricing.py`, `config.py`, `adapters/`, `validate.py`,
tests, architecture documentation, and the license. Its MIT notice is reproduced
in [NOTICE](../NOTICE).

### Adopted and adapted

| Design | TokenDefrag implementation |
|---|---|
| Reconstruct each request from its transcript branch | Parent UUID chains are rebuilt per response; streaming fragments are joined and response IDs deduplicated across resumed files. |
| Price actual recorded usage | Baseline input, output, cache reads, and separate 5m/1h cache writes come from response usage, not character-derived pseudo-usage. |
| Condense old turns only at a new user prompt | A user text message without tool results gates pruning; the first prompt and recent prompts/work are preserved. |
| Deterministic, extractive summary | A bounded local summary retains user requests, conclusions, file actions, commands, and errors. Phase 0 makes no model request and writes no history content. |
| Head, tail, and error lines for large output | The estimator retains these lines and models a local recovery pointer. No recovery file is written in Phase 0. |
| Frozen replay | Tool-result replacements and prune boundaries are fingerprinted and reused within a reconstructed conversation. |
| Cache rewrite is not free | A history edit invalidates the suffix and is priced as a fresh cache write. Subsequent calls use the frozen shorter prompt. |
| Correctness before savings | Thinking blocks are not edited client-side. The enforcing scenario models the API's documented `drop_block` behavior for prunes and skips smaller edits before thinking. |
| Shadow first, paired eval later | These remain explicit later phases. Phase 0 claims no measured live savings. |

The Go estimator adapts the approaches and selected logic in the pinned Python
source, including raw-history prune sizing, the bounded extractive summary, and
image/tool-input token heuristics. A content-free comparison on 2026-11-27 matched
all nine prune calls and boundaries across 1,188 shared responses on the reviewed
corpus. TokenDefrag does **not** claim general behavioral or numerical parity:
per-call estimates still differ. JSON minification and terminal-noise rewrites
were added later, in TokenDefrag's own order (see below).

### Changed

- Conservative cache model: only the first recorded prompt's stable floor remains
  readable after a history edit; the edited suffix is charged as a rewrite.
- No persistent content in Phase 0. Summaries exist only in process memory.
- Unknown models are explicitly unpriced and excluded from dollar totals, never
  silently assigned a fallback model's price.
- Session and project identifiers are pseudonymized in both text and JSON.
- Current provider pricing is pinned in `prices.yaml`; network refresh is absent.
- The implementation is Go rather than Python, for a single static executable.
- Lossless rules run first. Noise stripping collapses repeated lines before the
  large-output decision, and minified JSON is used only when it fits under the
  trim threshold; otherwise the pretty-printed lines are trimmed, as in
  Lightfoot. Lightfoot decides on trimming before collapsing repeats.
- Older tool-result rewrites on a warm cache must pass the same break-even test
  as a prune.
- Per-rule net savings are reported in dollars and add up to the total.

### Rejected

- **Hook-only shell-output rewriting.** It cannot see built-in Read/Grep results
  and measures the wrong counterfactual. This is not TokenDefrag's architecture.
- Mid-task old-turn pruning in the default design.
- A model-written summary by default, or any request using a subscription login.
- Enabling live request rewriting by default.

## CodeBurn

- Repository: https://github.com/getagentseal/codeburn
- **Commit studied:** `29c1de87bbf891d9275a0b9d4be97d04bade4ba9`
- Commit date: 2026-11-23T15:31:27+01:00
- License: MIT

The parser and provider documentation informed JSONL discovery, cache-write TTL
splitting, streaming-response deduplication, and API-equivalent cost labeling.
CodeBurn's README also informed TokenDefrag's documentation and screenshot style;
its prose and visual identity were not copied.

## JetBrains RTK benchmark

Source: https://blog.jetbrains.com/ai/2026/07/rtk-claude-code-token-savings/
(published July 2026; rtk v0.43.0, Claude Code 2.1.201, paired SkillsBench runs).

The reported result was **+7.6% median cost at low reasoning effort** and
approximately zero difference at high effort, not the advertised 60–90% saving.
Three measurement lessons directly shape this estimator:

1. Never compare a rewrite against raw output the agent had already truncated.
   TokenDefrag's baseline is the recorded request usage.
2. Price cached re-reads at their own rates, not uncached-input rates.
3. A tool's diff is not a bill. Only a future paired eval using billed usage and
   pass rates can substantiate live savings and quality.
