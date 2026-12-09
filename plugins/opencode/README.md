# TokenDefrag plugin for OpenCode

The OpenCode V2 plugin uses a local `tokendefrag engine --stdio` process.
By default it measures what it could shorten. In live mode it
shortens eligible plain-text tool results and failed shell logs before dispatch.

## Install

```sh
tokendefrag opencode install     # writes ~/.config/opencode/plugins/tokendefrag/index.ts
tokendefrag live on              # optional; enables live mode in both adapters
tokendefrag stats                # after some sessions
tokendefrag live off             # back to shadow mode
tokendefrag opencode uninstall
```

The installed copy points at the `tokendefrag` binary that installed it, using
the link on `PATH` (for example `/opt/homebrew/bin/tokendefrag`) when it points
at the same binary, so package upgrades do not leave it on a removed version.
The Homebrew cask also runs `tokendefrag opencode refresh` after each install or
upgrade, which rewrites an installed plugin with the new version's code and does
nothing otherwise. Restart OpenCode afterwards to load it. To load
it from somewhere else, add the directory to `plugins` in `opencode.json`, with an
optional binary path:

```jsonc
{
  "plugins": [{ "package": "/path/to/plugins/opencode", "options": { "binary": "/usr/local/bin/tokendefrag" } }]
}
```

## How it works

- It uses OpenCode's `context` hook, which runs before the request is built for
  a provider. That is why it works the same for Anthropic, Bedrock, OpenAI-style
  gateways, and every other provider.
- Shadow sends a copy asynchronously. Live waits up to 250 ms for the local
  engine's reply and leaves the request unchanged if the engine is busy,
  unavailable, or cannot produce a valid edit.
- Live edits fresh plain-text results and the log part of a failed shell result,
  keeping the exit status, media, tool IDs, and provider metadata intact. It replays
  frozen edits for matching results. Original shortened logs and frozen rewrites
  are stored locally with owner-only permissions.
- `tokendefrag off` bypasses both modes. The mode file is rechecked at most
  once a second.

Usage is not visible inside the hook. Each ledger record instead keeps a
pseudonym of OpenCode's session ID, and `stats` joins each rewrite to the call
OpenCode recorded in its database (read-only, numbers only) right after the
plan. Matched rewrites show the provider-reported usage, an estimated original
built as for the Claude Code proxy, and list prices; prices for unlisted models
are inferred from OpenCode's recorded costs. Pass `--opencode-db` for another
database. Records written before this join existed, and calls OpenCode did not
record, stay unpriced. `tokendefrag estimate --agent opencode` remains the
offline what-if for all of OpenCode's history.

## Tests

```sh
task test-plugin   # bun test against a freshly built binary
```

`task demo` also runs an isolated OpenCode CLI session against a mock provider
and checks that the outgoing failed shell log is shorter and still contains the
buried diagnostic and exit status.
