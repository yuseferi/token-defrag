# TokenDefrag for OpenCode CLI and Desktop

**CLI tested · [Desktop tested on macOS](../../docs/eval.md#desktop-smoke-tests)**

The OpenCode V2 plugin uses a local `tokendefrag engine --stdio` process.
By default it measures what it could shorten. In live mode it
shortens eligible plain-text tool results and failed shell logs before dispatch.

## Install

In the [dashboard](../../docs/dashboard.md), select **Integrations → Install for OpenCode**.
Use **Optimize** to change only OpenCode. The CLI `live on` and `live off` commands below
replace this preference and also set the default for the optional Claude CLI launcher.

```sh
tokendefrag opencode install     # writes ~/.config/opencode/plugins/tokendefrag/index.ts
tokendefrag live on              # optional; also sets the Claude CLI proxy default
tokendefrag stats                # after some sessions
```

Use `tokendefrag live off` for shadow mode or `tokendefrag opencode uninstall` to remove
the plugin. The native Claude Bash hook has its own mode.

The installed copy points at the `tokendefrag` binary that installed it, using
the link on `PATH` (for example `/opt/homebrew/bin/tokendefrag`) when it points
at the same binary, so package upgrades do not leave it on a removed version.
The Homebrew cask also runs `tokendefrag opencode refresh` after each install or
upgrade, which rewrites an installed plugin with the new version's code and does
nothing otherwise. OpenCode V2 reloads plugins automatically. To load
it from somewhere else, add the directory to `plugins` in `opencode.json`, with an
optional binary path:

```jsonc
{
  "plugins": [{ "package": "/path/to/plugins/opencode", "options": { "binary": "/usr/local/bin/tokendefrag" } }]
}
```

## OpenCode Desktop

TokenDefrag uses the [OpenCode V2 server plugin](https://opencode.ai/docs/build/plugins/)
to process tool results. We verified live rewriting with Desktop's local server on macOS.
Remote servers were not part of this test. There is no separate GUI panel.

1. **Find the server.** For a local server sharing your CLI configuration, the installation
   above is enough. For a remote server, run the commands on the server host as the user
   running OpenCode. The binary, plugin, recovery files and stats live there.
2. **Check the configuration.** `tokendefrag opencode install` writes to
   `$XDG_CONFIG_HOME/opencode/plugins/tokendefrag/index.ts` or the default path above.
   The server must use that configuration directory and be able to run the installed binary.
3. **Check for activity.** Run `tokendefrag stats --since 1d`, then use Desktop to run a
   task that reads a file and sends the result back to the model. Run the same stats command
   again. Look for an increase in OpenCode requests. Keep other OpenCode sessions idle during
   this check because CLI and Desktop activity share the same counters.

Shadow mode is enough for this check. An increase shows the engine saw requests; it doesn't
verify live rewriting. `tokendefrag live on` applies across sessions sharing that mode file.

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
