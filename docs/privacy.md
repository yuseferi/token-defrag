# Privacy

TokenDefrag has no account, no telemetry, no hosted service, and makes no model
requests of its own. This page lists exactly what it reads and writes.

## `estimate`

`tokendefrag estimate` reads local history and prints counts, costs,
pseudonymous identifiers, configuration, and assumptions. It has no network
client.

- **Claude Code:** `~/.claude/projects` (or `$CLAUDE_CONFIG_DIR/projects`, or
  `--root`), recursively discovering `*.jsonl`, opened read-only. File
  modification time selects transcripts for `--since`.
- **OpenCode:** `~/.local/share/opencode/opencode.db` (or
  `$XDG_DATA_HOME/opencode/opencode.db`, or `--opencode-db`), opened read-only
  with `query_only`. Only the `session_v2` and `session_message` tables are
  queried. The same database holds `credential`, `account`, and other tables;
  TokenDefrag never reads them. Session update time selects sessions for
  `--since`.
- **Codex CLI:** rollout JSONL under `$CODEX_HOME/sessions` (default
  `~/.codex/sessions`, or `--codex-home`), read-only. `history.jsonl`,
  credentials and configuration are not read.
- **Pi:** session JSONL under `~/.pi/agent/sessions` (or `--pi-dir`),
  read-only. The header's working directory is used only for filtering and
  pseudonymization. Both agents select files by modification time.
- **Inferred prices:** for OpenCode and Pi models the pinned table does not price,
  TokenDefrag reads only the token counts and recorded cost of each call to fit
  per-token prices. `--no-infer-prices` turns this off.

It does not print or persist prompt text, assistant responses, source code, tool
output, absolute paths, project names, session IDs, or credentials. Parse errors
are generic rather than echoing paths or content. Model IDs are printed (for
example in the inferred-price table); they are not content.

Reports use 12-character SHA-256 prefixes as pseudonyms for projects and
sessions. They correlate runs but are not anonymization against someone who
already knows the original low-entropy identifiers.

## Shadow mode: `tokendefrag claude`

`tokendefrag claude` starts a proxy on `127.0.0.1` for the lifetime of the
Claude Code process and points `ANTHROPIC_BASE_URL` at it. If
`ANTHROPIC_BASE_URL` was already set (for example to an LLM gateway), that
gateway stays the upstream.

- Every request and response is forwarded **byte for byte**, headers and
  credentials included. Credentials are never read into the shadow engine,
  stored, or logged.
- Requests with a foreign `Host` header, or with an `Origin` header (a browser),
  are refused.
- A copy of each `/v1/messages` request body is parsed in memory to plan what
  TokenDefrag would condense, then discarded. From the response, only the usage
  fields are read.
- Bedrock and Vertex sessions (`CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`)
  are started without the proxy.

## OpenCode plugin

`tokendefrag opencode install` writes one file,
`~/.config/opencode/plugins/tokendefrag/index.ts`. The plugin starts
`tokendefrag engine --stdio` as a child process and, before each model request,
writes a copy of the outgoing messages to the child's standard input. Binary
media and provider metadata are omitted. In shadow mode the copy stays in
memory and the request is unchanged. In live mode the engine may shorten
plain-text tool results and failed shell logs. Shortened originals and frozen
replacements are stored locally as described below.
`tokendefrag opencode uninstall` removes the file.

## Pi extension

Pi runs the extension only when you opt in with `tokendefrag pi` or load it
manually with `pi -e`. It passes supported
conversation text and tool results to the local engine before provider
serialization. Shadow mode leaves the context unchanged and records approximate
metrics, not provider usage. Explicit Pi live mode can keep replaced tool text
and rewrite state locally for recovery and replay. The extension does not
modify Pi's transcript or make network calls. See the [Pi extension guide](../plugins/pi/README.md).

## Native full-context mode

The experimental Claude mod uses `http.fetch` and `turn.step`. Unlike the standalone
Bash hook it can see the full Messages body, including system instructions, conversation
history, tool inputs and results. It sends the body, session identifier and numeric
planning metadata to the local Go executable through stdin. The bridge does not forward
request headers or open a listening port. Claude handles the network request and response.
The plugin runs with your local user's permissions. The same usage ledger, live recovery
files and replay state as the request planner apply. Live recovery files may be written
before a send even if Claude later rejects it. An empty `native.lock` coordinates commits.
Exported plugins contain the executable path and mode. Keep their directory private.

When the mod sees no supported request, its `tool.call` handler can pass a completed
Bash command, tool ID and result to the same local binary over stdin. It does not run
the command again. The standalone hook's recovery rules apply. The hook ledger marks
these observations with `native_fallback`; they do not count as API calls.

## Local dashboard

`tokendefrag dashboard` listens on `127.0.0.1` only while the command runs. The private
link contains a random session key in its URL fragment. Keep the link private. The page
removes the fragment and keeps the key in tab session storage. Stopping the process
invalidates it. The theme, refresh interval and sidebar preference are kept in local storage
for that browser origin. The dashboard reports managed storage sizes and can remove expired
recovery and replay files after confirmation.

The dashboard reads local numeric ledgers and inspects integration settings. It returns
aggregates, a recent activity list with fixed categories and timing, and configuration
status. It doesn't serve transcripts, paths, models, recovery files or session identifiers.
Changing an integration updates the same local files as the CLI. A local `settings.lock`
serializes configuration changes; the file contains no user data.

## Claude user settings

`tokendefrag claude install-hooks` adds a Bash `PostToolUse` command to the user-level
`~/.claude/settings.json` (or `$CLAUDE_CONFIG_DIR/settings.json`). It writes an absolute
executable path, reformats the JSON and replaces the file with owner-only permissions.
This affects projects using those settings. `tokendefrag claude uninstall-hooks` removes
the managed entry. Purging data leaves the hook installed; uninstall it separately.

## What TokenDefrag writes

Local measurements and recovery data live under `~/.tokendefrag` (or `$TOKENDEFRAG_HOME`), created with
owner-only permissions:

| Path | Contents |
|---|---|
| `mode` | `shadow`, `live`, or `off` |
| `opencode-mode` | Optional OpenCode-only preference set by the dashboard. Global pause takes precedence. |
| `hook-trim` | Native hook middle-line trimming preference (`enabled` by default, or `disabled`) |
| `stats/claude-hook.jsonl` | One line per supported Bash output: schema version, timestamp, live flag, estimated before/after tokens, processing duration and failure flag. No commands, paths, tool IDs, session IDs or output text. |
| `stats/ledger.jsonl` | One line per measured request: time, agent, pseudonymous session, model ID, message count, token usage when visible, would-be usage and cost, approximate tokens per rule, summary-recall counts, planning time, and error codes. When local validation rejects a rewrite, the `validation` field records structural reason codes for the original and proposed requests (`ok` means the original passed). Never content, paths, or credentials. |
| `condensed/`, `history/` | Live mode only: original text for recovery pointers, including opt-in JSON tables, grouped grep results, overlapping reads and summarized turns. Exact duplicate references reuse a complete result in context without saving another copy. This is **content**. |
| `state/` | Live mode only: one file per conversation with the rewritten text and summaries, so a restart sends the same bytes and the provider's prompt cache stays valid. This is **content**. |

`TOKENDEFRAG_STRUCTURED` selects local formatting rules. It does not enable live mode.
Frozen references in `state/` include tool-call IDs and fingerprints for replay validation.

Shadow mode changes nothing, so it writes neither directory. Live mode
(`tokendefrag live on`) writes both, owner-only, and deletes files not touched
for 30 days when the Claude Code proxy or a plugin engine starts. `tokendefrag purge --yes`
removes them at once.

The experimental `claude-hook` reads a Bash event locally and makes no network calls.
Shadow records numeric observations only. Live reductions count replacements returned by
the hook, not provider-confirmed usage. With `claude-hook --live`, it saves the full original stdout
of each trimmed result under `condensed/`. This can include secrets. The replacement
includes the absolute recovery path, which Claude can send to the provider. The hook
doesn't run the 30-day cleanup itself. Hook-only users should remove unneeded originals
manually, especially when using a custom `$TOKENDEFRAG_HOME`.

`tokendefrag purge --yes` deletes `~/.tokendefrag`. It never removes an agent
transcript, and an environment variable never decides what it deletes.

## Accounts managed by an organization

Shadow mode forwards requests unchanged, but `tokendefrag claude` still adds a
local hop to the request path. If your account is managed by an organization,
check its policy on local tooling first. `estimate` and the OpenCode plugin add
no network hop.

## Reporting a privacy issue

Do not include prompts, code, credentials, or original transcripts in a public
issue. Provide a synthetic reproduction and numeric environment details instead.
