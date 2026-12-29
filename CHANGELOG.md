# Changelog

All notable changes to TokenDefrag are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/). Versions are released automatically
from Conventional Commit messages; each release's notes are on the
[Releases page](https://github.com/yuseferi/token-defrag/releases).

## Unreleased

### Changed

- Older turns are summarized only after the prompt cache has expired. Summarizing a warm cache cost 18%
  more in a real test. `--threshold N` still allows it in `estimate` and `eval run`.
- After a break, conversations past 30,000 tokens are summarized and about 20,000 tokens of recent work stay
  word for word.
- File reads are never shortened, because Claude reopened the originals to get the rest.
- Summaries can be up to twice as long, to keep more detail.
- `estimate` charges for rereading content that a summary removed.

### Fixed

- Another tool's `claude-hook.sh` is no longer mistaken for TokenDefrag's own hook.
- `stats` prices one-hour cache writes at the one-hour rate.
- Ctrl+C stops the dashboard within about a second and without an error when a browser holds an unused connection.

### Removed

- The Claude Code Bash hook, including its use in Claude Desktop. `tokendefrag claude install-hooks` is gone,
  and **hooks that are already installed stop shortening output**. They do nothing and are safe to leave until
  you remove them with `tokendefrag claude uninstall-hooks` or from the dashboard. The hook couldn't summarize
  older turns, so it saved very little. Use `tokendefrag claude --live` instead.

### Added

- `tokendefrag doctor --check-updates` asks GitHub whether a newer release exists. It never runs on its own.

- Offline rates for Claude Opus 5.6, Sonnet 5.6 and GPT-6.3 Astra, including
  separate Bedrock Global, US and in-region pricing and Astra's long-context tier.

- `tokendefrag dashboard`: an optional, local-only browser view of trends, recent
  activity, storage and integration settings. It listens on `127.0.0.1` while running.

- Experimental `tokendefrag claude --native [--live]`: full-context planning for one
  Claude Code CLI session without a proxy.

- `tokendefrag stats` reports Claude Bash hook activity separately from API requests.
  The dashboard can set OpenCode's mode independently of other integrations.

- Opt-in JSON tables, grep path grouping and overlapping read references via
  `TOKENDEFRAG_STRUCTURED`. `task quality` checks preservation and replay, and
  the paired eval includes a `middle-record` task.

- Exact duplicate detection for fresh Read, NotebookRead, Grep and Glob output.
  References require an identical full result in recent context and are rechecked on replay.
  Historical replacements now require identical successful results. Tool-output rewrites
  skip skill instructions, recognized instruction files and direct recovery reads.

- `tokendefrag stats` reports provider-reported usage and list-price savings
  for OpenCode live rewrites by joining each rewrite to the call OpenCode
  recorded in its local database (read-only). Ledger records keep only a
  pseudonym of OpenCode's session ID.

- Price current OpenAI models for Codex estimates, including long-context tiers
  and published historical Codex model rates; account for reported cache writes
  and model-specific rebuild premiums.

- Estimate local Codex CLI and Pi sessions read-only, with automatic-cache
  accounting and Pi recorded-cost price inference.

- Experimental OpenCode V2 live mode: shorten fresh plain-text tool results,
  retain local recovery copies when trimming, and replay frozen edits.

- **Live mode for Claude Code (experimental)**: `tokendefrag live on` (or
  `tokendefrag claude --live` for one session) makes the local proxy send
  condensed requests. It is opt-in and `tokendefrag off` bypasses it at once.
  - Only the `messages` array changes: every message the rules did not edit is
    re-sent byte for byte, and the system prompt, tools, and headers are never
    touched.
  - Signed thinking blocks that a summary would leave bound to history it no
    longer has are removed from the completed turns it keeps; older history is
    left alone when thinking blocks follow it.
  - If the API answers 400, 413, or 422 to a condensed request, the original is
    sent, the rejected rewrite is forgotten, and that conversation backs off to
    replaying what the model already accepted, then to no rewriting.
  - Rewrites and summaries are saved per conversation under `~/.tokendefrag/state`
    so a restart replays identical bytes; originals are kept under
    `condensed/` and `history/`. Files untouched for 30 days are removed.
  - `stats` shows live requests as the billed cost beside a modelled baseline,
    and counts rejected rewrites.
- **OpenCode support in `estimate`**: reads OpenCode's local database read-only
  (session and message tables only), rebuilds each call's request, and handles
  compactions, tool errors, and injected notes. `--agent claude|opencode|all`
  (default: all that exist) and `--opencode-db`. A per-agent table compares
  TokenDefrag's baseline with the cost the agent recorded.
- **Inferred prices** for models outside the pinned table, fitted from
  OpenCode's own per-call costs and accepted only on an exact linear fit.
  `--no-infer-prices` disables it.
- **Summary recall**: the share of later references to condensed turns that are
  still in context, in `estimate`, `stats`, and JSON.
- **Shadow mode for Claude Code**: `tokendefrag claude [args]` runs Claude Code
  through a loopback proxy that forwards everything byte for byte, reads usage
  from the response, and records would-be savings in a numeric ledger. An
  existing `ANTHROPIC_BASE_URL` stays the upstream.
- **Shadow mode for OpenCode**: a plugin (`tokendefrag opencode install`) that
  hands a copy of each request to `tokendefrag engine --stdio` without waiting,
  verified end to end against OpenCode 2.4.2 with a mock provider.
- `tokendefrag stats`, `tokendefrag off` / `on`, `tokendefrag shadow on`.
- **Paired eval**: `tokendefrag eval run` runs synthetic coding tasks with and
  without TokenDefrag and compares billed cost and pass rate. TokenDefrag runs
  send condensed requests through a per-run proxy that stores every original
  first and falls back to the original request if the provider rejects it. A
  mock model API with prompt-cache-accurate usage makes `--mock` runs free;
  real runs need `TOKENDEFRAG_EVAL_API_KEY`, `--budget`, and `--yes`.
- `eval run --simulate-as MODEL`: run real Claude Code against a local,
  Anthropic-compatible backend (for example Ollama) for free, pricing every
  sent request as `MODEL` with simulated prompt caching.
- `eval run` works with gateways that expect a bearer token, such as OpenCode
  Go (`TOKENDEFRAG_EVAL_AUTH_TOKEN`), and `--threshold` lowers the summary
  trigger for models with smaller context windows.
- Request validation for condensed conversations (tool-call pairing, shape).
- Automatic semantic releases: after CI passes on `main`, Conventional Commit
  messages decide the next version, and GoReleaser publishes binaries,
  checksums, grouped release notes, and the Homebrew cask. A checksum-verifying
  install script.
- Logo, concept illustrations, and a social preview image.

- `json_minify` and `noise_strip` rules for fresh tool output: lossless JSON
  compaction, ANSI and progress-redraw removal, and collapsed runs of identical
  lines. They run before the large-output trim and skip results with images.
- Per-rule `net_savings_usd`, which includes frozen replays and cache rebuilds
  and adds up to the total saving; the text report now ranks rules by it.
- `session_length` buckets (1-49, 50-199, 200+ calls) with spend share and saving.
- `estimate --top N` and `estimate --verbose`. Safety counters, gross per-rule
  effects, and the assumptions list moved behind `--verbose`; JSON is unchanged
  apart from the new fields.
- A reproducible synthetic benchmark corpus (`internal/synth`), `make bench`
  generating `docs/benchmarks.md`, and
  `make perf`.

### Changed

- `stats` separates live summaries from replayed summaries, shows observed and
  estimated-original prompt cache usage, and surfaces skip and error reasons.
  Live dollar figures are labeled as usage at list prices.
- Requires Go 1.27 (toolchain 1.27.4); dependencies updated.
- Shadow-mode state is bounded: idle conversations are dropped after six hours
  and at most 512 are kept, so long-running proxies and plugins stay small.
- Redesigned text report: cost shares with bars, thousands separators, and a
  clear before/after block.
- Older tool-result rewrites (stale reads, repeated searches, old large outputs)
  are now gated by cache break-even on warm caches, like prunes. Without the gate
  the permissive scenario could lose money on long sessions.
- The estimator is about 6x faster and uses about 14x less memory on a month of
  real transcripts: each journal entry is decoded once, transcripts are parsed
  once for both scenarios, scenarios run concurrently, the next file is parsed
  in the background, and blocks are copied only when rewritten.
- `doctor` reads the price date and model count from the embedded table.
- Docs graphics render real CLI output on the synthetic corpus.

### Fixed

- `tokendefrag opencode install` records the binary's link on `PATH` instead of
  the versioned Homebrew path, so upgrades no longer leave the plugin on an old
  or removed version. New `tokendefrag opencode refresh`, run by the Homebrew
  cask after each install or upgrade, rewrites an installed plugin.

- Live mode aborts the response when the upstream stream breaks midway instead
  of ending it cleanly, keeps query parameters from a configured upstream URL,
  retries the original only for invalid-request rejections (never for 413), and
  removes headers nominated by `Connection`.
- Price tables reject negative or non-finite rates in every field, and a zero
  input rate with a long-context tier no longer breaks `estimate --json`.
- One malformed OpenCode row no longer disables price inference; inference
  failures are counted in the report.
- Estimates skip a JSONL record over 64 MiB instead of losing the whole session
  file, count Claude subagent sessions under their project, read Codex custom
  tool inputs and compacted tool history, and accept OpenCode database paths
  containing `#`.
- The Pi extension keeps measuring after compaction and counts tool-result
  usage in estimates.
- Estimates report skipped oversized records, no longer count auxiliary usage
  (such as Pi tool results) as API calls, and keep the right project when
  `--root` points at a project directory or a single subagent file.
- Price tables again require positive cache-write multipliers, and
  `estimate --since ''` is rejected like `stats --since ''`.
- Live mode no longer treats a capped default `Read` as covering a whole file,
  and the live `stats` baseline trusts an observed cache read after a model
  switch and no longer reads a cold cache into TokenDefrag's own prunes.
- Live mode preserves images and documents in stale results, no longer stubs a
  different part of a file, and does not reuse a summary after history changes.
- `stats --since` rejects empty or overflowing durations instead of crashing or
  using a wrapped duration.
- `stats` shows rejected rewrites even when no live rewrite succeeded.
- Headless Claude evals no longer inherit unrelated environment credentials.
- Paired eval results now record elapsed time for each run.
- `stats` no longer reports a live loss when the prompt cache was cold anyway:
  the estimated cost without TokenDefrag now assumes a cold cache after a model
  switch or when the provider read nothing from the cache, not only after an
  hour idle.
- The paired eval no longer scores runs whose requests the model API refused
  (usage limit, spent budget, bad credentials): it stops and says so, instead of
  reporting the refused runs as cheap failures.
- `go install` builds report their module version instead of `dev`.
- Independent review fixes:
  - The shadow proxy streams requests upstream while copying them on the side,
    instead of buffering them first; it never adds compression of its own, so
    responses reach the agent byte for byte.
  - The eval's live proxy does not follow redirects, so credentials such as
    `x-api-key` cannot be replayed to another host.
  - Results that mix text with an image or document are never trimmed.
  - The eval budget reserves each request's worst case before sending it and
    stops on unpriceable usage; task names are restricted to safe path
    components; task commands get a credential-free environment; eval output
    is owner-only.
  - Frozen rewrites keep a fingerprint instead of the original text, so a
    long-running session's memory stays bounded.
  - Late responses can no longer move a conversation's state backwards;
    concurrent mode checks are synchronized; recall is recorded per request, so
    `stats --since` counts only its window.
  - Inferred prices are scoped to their provider, models with no observed
    input or only zero costs stay unpriced, rule firings count on unpriced
    calls, and gross per-rule effects classify new history edits correctly.
  - The OpenCode plugin sends an allowlisted, text-only copy (no Buffers or
    provider metadata) and checks its size in bytes; the engine skips an
    oversized request instead of stopping.
  - `tokendefrag claude` passes an interrupt on to Claude Code when it has no
    terminal.

- Replaced the incorrect absolute thinking-block pruning ban with independent
  permissive and enforcing-account scenarios using documented `drop_block`
  pruning behavior.
- Corrected prune scaling, warm/cold triggers, frozen prune replay, and
  cache-rewrite accounting.
- Kept new prune boundaries and structural fingerprints in original request
  coordinates; replacement prunes replay byte-identically on later requests.
- Corrected prune sizing to use raw request history while replaying frozen output
  rewrites, eliminating an incorrect extra cold-trigger prune.
- Ported extractive-summary ordering/clipping and structured tool-result image
  sizing; aligned tool-input JSON token counting with the reference heuristic.
- Aligned session state with per-journal first-prompt identity and carried the
  previous transformed prompt size into subsequent prune decisions.
- Prevented replacement-prune calls from counting the previous dropped span
  twice, and prevented inactive prune records or changed resumed suffixes from
  manufacturing replay savings.
- Selected at most one history rewrite per result and attributed frozen output
  savings only when their tool result survives the active prune boundary.
- Kept already-pruned resumed suffixes intact while allowing new turns, instead of
  reapplying original raw-message boundaries to the shorter request. Recorded usage
  already includes that shorter prompt, so no second old-turn reduction is claimed.
- Kept complete request sequences for recently modified transcripts instead of
  truncating their history by individual assistant timestamps.

### Added

- Offline `tokendefrag estimate` with text and JSON reports.
- Reconstruction of Claude Code conversation branches from JSONL transcripts.
- Recorded-usage pricing with separate five-minute and one-hour cache writes.
- Frozen-rule simulation for old-turn summaries, stale reads, repeated searches,
  and large tool output, including history-edit cache rewrite charges.
- Pinned local pricing table, pseudonymous reports, filters, and validation tests.
- Local `doctor` and explicit `purge` commands.
- Design, prior-art, methodology, and privacy documentation.
- Cross-platform CI and checksum-producing release workflows.
