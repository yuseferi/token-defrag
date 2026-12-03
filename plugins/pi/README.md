# Pi extension (experimental, explicit opt-in)

The TokenDefrag launcher loads the bundled extension for one Pi session and
doesn't change Pi settings. It uses the Pi 1.7.0 `context_with_system` API,
which is not available in Pi 0.78.0.

```sh
tokendefrag pi --shadow
tokendefrag pi --live
tokendefrag pi --live -- --model anthropic/claude-sonnet-4-6
```

`tokendefrag pi` defaults to shadow, even when TokenDefrag's global mode is
live. `tokendefrag off` overrides both modes. Start plain `pi` to opt out.

For extension development, you can also load the source directly with
`pi -e ./plugins/pi/index.ts`. This uses `TOKENDEFRAG_BIN` (if set) or the
`tokendefrag` on `PATH`. Set `TOKENDEFRAG_PI_MODE=live` to opt the manually
loaded extension into live mode.

Shadow sends no edits and stores numeric estimates and pseudonyms only in the
local TokenDefrag stats ledger under Pi. The estimates cover recognized
conversation text and fresh/replayed tool-result rules; system prompt, tool
declarations, image bytes, signatures and provider serialization are excluded.
Pi's compaction and branch summaries, visible bash executions and custom
messages are projected as user messages as Pi sends them; those original
messages are never rewritten. Bash executions excluded from context are skipped.
Unknown, mixed, or failed tool results and mid-conversation system patches
skip the whole context. These are not full-request token counts or billed
usage. Pi does not provide a reliable attempt ID connecting context hooks to
provider retries and message events, so no provider usage is attributed.

Live only supports provider `anthropic` with API `anthropic-messages`. It
applies conservative engine-validated edits to fresh, unsigned, single-block
plain-text tool results and replays matching previously accepted edits. Live
can persist original tool output for recovery and frozen rewrite state in
TokenDefrag's private home; see the main live-mode documentation. Other
providers remain shadow-only. Timeout, invalid shape, missing engine, off,
or an unsafe result sends the original context. No TokenDefrag network or
additional model requests are made.

The hook is before provider serialization and other extensions can alter the
context later. It does not verify the eventual payload or provider acceptance,
and cannot resend the original if a provider rejects an edited request. A
timeout or changed/unsupported later context can prevent replay and affect the
prompt cache. Pi's session transcript is not modified by this extension.
