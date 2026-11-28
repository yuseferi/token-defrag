# TokenDefrag plugin for OpenCode

Shadow mode for OpenCode: before every model request, the plugin hands a copy of
the outgoing messages to `tokendefrag engine --stdio`, which works out what
TokenDefrag would condense and records the numbers in `~/.tokendefrag`. The
request is never changed, delayed, or blocked.

## Install

```sh
tokendefrag opencode install     # writes ~/.config/opencode/plugins/tokendefrag/index.ts
tokendefrag stats                # after some sessions
tokendefrag opencode uninstall
```

The installed copy points at the `tokendefrag` binary that installed it. To load
it from somewhere else, add the directory to `plugins` in `opencode.json`, with an
optional binary path:

```jsonc
{
  "plugins": [{ "package": "/path/to/plugins/opencode", "options": { "binary": "/usr/local/bin/tokendefrag" } }]
}
```

## How it stays out of the way

- It uses OpenCode's `context` hook, which runs before the request is built for
  a provider. That is why it works the same for Anthropic, Bedrock, OpenAI-style
  gateways, and every other provider.
- The copy is written to the engine's standard input without waiting for an
  answer. If the engine falls behind, requests are skipped rather than queued.
- If the binary is missing or crashes, the plugin stops measuring after three
  attempts. The session is unaffected.
- Media bytes are never sent. Nothing is written except the numeric ledger.
- `tokendefrag off` stops measuring immediately.

Usage is not visible inside the hook, so `stats` reports approximate tokens for
OpenCode; `tokendefrag estimate --agent opencode` prices the same sessions from
OpenCode's database.

## Tests

```sh
task test-plugin   # bun test against a freshly built binary
```

It was also checked end to end against OpenCode 2.4.2 in an isolated
configuration with a mock Anthropic-compatible provider, including a real tool
call.
