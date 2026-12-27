# Command reference

Release binaries cover macOS and Linux (arm64 and amd64). The install script verifies
`SHA256SUMS` and installs `tokendefrag` and its `tdf` alias into `~/.local/bin`. To build from
source with Go 1.27.4 or newer, run `go build -trimpath -o bin/tokendefrag ./cmd/tokendefrag`
or `task build` from the checkout.

| Command | Purpose |
|---|---|
| `tokendefrag dashboard [--port N] [--no-open]` | Start the [local dashboard](dashboard.md); Ctrl+C stops it |
| `tokendefrag claude --native [--live] [args...]` | Try native full-context optimization for one CLI session. Defaults to shadow. |
| `tokendefrag claude export-native [--live] NEW_DIRECTORY` | Generate a local Claude plugin marketplace. Does not install or enable it. |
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

## Native full-context mode

Experimental. Requires TokenDefrag v0.13.0 or later and a recent Claude Code build that
supports [mods](https://code.claude.com/docs/en/plugins/mods/overview). Most users only need
the standard Bash hook; don't combine it with an exported plugin.

```sh
tokendefrag claude --native            # measure one session, no changes to messages
tokendefrag claude --native --live     # start a separate session with optimization enabled
tokendefrag stats --since 1d           # look for Native full-context mode
```

The launcher loads a temporary mod for the session. It bypasses the standalone Bash hook
from this build and leaves Claude's provider URL and authentication alone. The mod uses
the same local planner as the CLI proxy for eligible text results, repeated reads,
historical edits, summary recovery and cache-aware decisions. It can process **the entire
Messages API body**, including private conversation content. See [privacy](privacy.md#native-full-context-mode).

Look for an increase in **Native full-context mode** completed steps. A launch message
alone doesn't prove the mod ran. Managed policy can prevent user mods from receiving
engine requests. The mod targets the main conversation on `https://api.anthropic.com/v1/messages`
and loopback HTTP fixtures, not Bedrock, Vertex or arbitrary gateways. Unsupported requests,
unavailable helpers and requests over 4 MiB pass through. No savings are guaranteed.
The dashboard's Bash switch applies only to the standalone hook. The `hook-trim` setting
also applies to the plugin's Bash-only fallback, not to full requests.

### Desktop local Code sessions

To try the plugin across sessions, use a stable binary location. The exported plugin
references that binary by absolute path. Choose a **new, private directory** that you
will keep. Don't share the generated folder: the path can identify your account.

```sh
tokendefrag claude export-native --live "$HOME/td-native-market"
```

Omit `--live` for a measurement-only export. The mode is embedded in the plugin. Review
the generated files. Remove the standalone hook with `tokendefrag claude uninstall-hooks`
if installed and check for project-specific duplicates. The exported mod skips processing
when it detects a conflicting user-level Bash hook. Use the two `/plugin` commands printed
by the exporter in Claude Code. Choose **user scope** for the CLI and local Desktop Code
sessions that share those settings. Start a new session and check `/plugin` and `stats`.
Disable or uninstall `tokendefrag-native@tokendefrag-local` through `/plugin` to stop using
it. `tokendefrag off` pauses processing immediately. Enabling a live export changes what
Claude sees on subsequent requests. Desktop Chat and Cowork are outside this integration.

**Desktop limitation:** the [in-app full-context test](eval.md#desktop-full-context-result)
showed the plugin as installed but did not verify a rewrite. If the native step count stays
at zero, check `tokendefrag stats --since 1d` for **Bash-only observations**. These
mean the plugin received completed Bash results but could not see a supported request.
It cannot summarize history in this mode. If neither count increases after an eligible
Bash command, disable the mod and use `tokendefrag claude install-hooks` in a new local
Code session. Add `--live` only when you want to change outputs.

Managed sessions can restrict engine events. For full requests, ask your administrator
to review [organization deployment](https://code.claude.com/docs/en/plugins/mods/admin#install-your-organizations-mods).
For a local marketplace, use an administrator-controlled absolute directory in managed
`extraKnownMarketplaces`, a relative plugin source and managed `enabledPlugins`. Verify
completed native steps after deployment. Separately, `live_unpriced_model` means the planner left
the request unchanged because the model has no known pricing.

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
| **Large-output trim** | Keeps the head, tail, detected diagnostics and outliers in repetitive progress logs over ~4k tokens. Useful lines can still be omitted. | Fresh output, before the model reads it |
| **JSON minify** | Removes whitespace from pretty-printed JSON. Key order, escapes, and numbers stay byte for byte. | Fresh output |
| **Terminal noise** | Strips ANSI codes, keeps the final frame of progress bars, collapses repeated lines with a count. | Fresh output |
| **Exact duplicates** | A repeated Read, NotebookRead, Grep or Glob with identical arguments and text points to the earlier full result. | Fresh output, within ten assistant turns |
| **Stale reads, repeated searches** | An older read or search points to a newer successful result with identical text. | At a prompt, only if the history edit pays for itself |

## Structured tool output (opt-in)

![Three synthetic examples: 240 JSON records shrink from 5,014 to 1,698 estimated tokens, 120 grep matches from 1,803 to 846, and a second overlapping read from 1,113 to 606.](assets/structured.gif)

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
[quality checks and workload comparison](eval.md#structured-output-checks).
