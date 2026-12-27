# Command reference

Release binaries cover macOS and Linux (arm64 and amd64). The install script verifies
`SHA256SUMS` and installs `tokendefrag` and its `tdf` alias into `~/.local/bin`. To build from
source with Go 1.27.4 or newer, run `go build -trimpath -o bin/tokendefrag ./cmd/tokendefrag`
or `task build` from the checkout.

| Command | Purpose |
|---|---|
| `tokendefrag dashboard [--port N] [--no-open]` | Start the [local dashboard](dashboard.md); Ctrl+C stops it |
| `tokendefrag estimate` | Replay past sessions offline and estimate the saving |
| `tokendefrag claude [--live\|--shadow] [args...]` | Run Claude Code through the local proxy (shadow unless live is on); the exit code passes through |
| `tokendefrag pi [--live\|--shadow] [args...]` | Run Pi with the bundled extension for this session; defaults to shadow |
| `tokendefrag claude install-hooks [--live]` | Add or update the native Bash hook for local Claude Code sessions |
| `tokendefrag claude doctor` / `tokendefrag claude uninstall-hooks` | Inspect or remove the managed hook |
| `tokendefrag live on \| off` | Enable rewriting for the Claude Code proxy and the OpenCode plugin, or return to shadow |
| `tokendefrag opencode install \| uninstall` | Add, update, or remove the OpenCode V2 plugin |
| `tokendefrag opencode refresh` | Update the plugin only if it is installed; the Homebrew cask runs this on upgrade |
| `tokendefrag stats [--since 7d] [--json]` | Shadow estimates and live rewrite counts, usage-based costs, and estimated savings |
| `tokendefrag off` / `on` | Bypass TokenDefrag, or restore global shadow mode and the hook's installed mode |
| `tokendefrag doctor` | Check transcript and database access and the price table |
| `tokendefrag purge --yes` | Remove `~/.tokendefrag` |
| `tokendefrag eval run \| report` | Paired benchmark with and without TokenDefrag ([evaluation guide](eval.md)) |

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

## Optional Claude CLI proxy

The standard Claude Code hook, OpenCode plugin and Pi extension work without a proxy.
For older-turn summaries, history rewrites or provider usage reporting, run
`tokendefrag claude --live` instead. This launches Claude Code CLI through a local
proxy and bypasses the native hook for that session. Check `tokendefrag stats --since 1d`
afterward. The dashboard server is separate and never forwards model requests.

`tokendefrag live on` and `tokendefrag live off` set the default for this launcher and
OpenCode, resetting any OpenCode-only preference. They don't change the native Claude hook.

## Compression rules

Available rules depend on the [integration](design.md). The native Bash hook applies only large-output trimming, JSON minification and terminal cleanup.

| Rule | What it does | When |
|---|---|---|
| **Old-turn summary** | Replaces older turns with a bounded extractive summary. Your first request and your last 3 prompts with their work stay verbatim. | At your next prompt, past 200k tokens, only if it pays for its cache rebuild |
| **Large-output trim** | Keeps the head, the tail, and detected diagnostic lines of output over ~4k tokens. | Fresh output, before the model reads it |
| **JSON minify** | Removes whitespace from pretty-printed JSON. Key order, escapes, and numbers stay byte for byte. | Fresh output |
| **Terminal noise** | Strips ANSI codes, keeps the final frame of progress bars, collapses repeated lines with a count. | Fresh output |
| **Exact duplicates** | A repeated Read, NotebookRead, Grep or Glob with identical arguments and text points to the earlier full result. | Fresh output, within ten assistant turns |
| **Stale reads, repeated searches** | An older read or search points to a newer successful result with identical text. | At a prompt, only if the history edit pays for itself |

## Structured tool output (opt-in)

![Three synthetic examples: 240 JSON records shrink from 5,014 to 1,698 estimated tokens, 120 grep matches from 1,803 to 846, and a second overlapping read from 1,113 to 606.](assets/structured.gif)

Try the experimental rules separately or together from a build of this checkout:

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
[quality checks and workload comparison](eval.md#structured-output-checks).
