# Local dashboard

From this checkout, run `task build` and `bin/tokendefrag dashboard`. A browser tab opens
on a random loopback port. Closing the tab doesn't stop the server; press **Ctrl+C** in the
terminal when you're finished. The dashboard runs independently of the coding agents.

```sh
tokendefrag dashboard --no-open          # print a private link instead
tokendefrag dashboard --port 8787        # choose a fixed local port
```

Keep the private link to yourself. It authorizes changes to your local integrations.
No Node runtime, separate database, account or external web resources are required.

![Overview, activity, rule insights, integration controls and settings with synthetic data](assets/dashboard.gif)

*Illustration using synthetic records. These values are not benchmark results.*

## Get started

1. Open **Integrations**. Pick **Install for Claude Code** or **Install for OpenCode**.
   New dashboard installs start in **Measure only**. If you already use TokenDefrag,
   your existing settings stay in effect. An older OpenCode plugin may need an update.
2. Start a local Claude Code session or use OpenCode to read a file and send the result
   to the model. For the Claude hook, use a foreground Bash command with text output.
3. Visit **Activity**. The page refreshes every ten seconds by default while visible. **Refresh**
   reads changes immediately. Installed means configured. Recently observed means
   the ledger recorded activity in the last five minutes, not that a process is running.
4. Turn on **Optimize** for the app you want. Each app has its own switch. Optimization
   can omit useful lines and save original output
   locally, including secrets. See [storage and privacy](privacy.md#local-dashboard).

## What the numbers mean

- The overview shows only integrations with activity in the selected period. Cost cards
  appear only when pricing is available. **Estimated tokens removed** adds estimated reductions from applied live edits across
  integrations. A replayed edit can reduce input more than once. These numbers don't
  establish a reduction in billing, subscription usage or provider-reported tokens.
- **Estimated API savings** compares estimated original and observed usage at list prices
  for live records with both measurements and pricing.
  The dashboard reads the ledger only; unlike `stats`, it doesn't join OpenCode database
  usage later. The native hook has no price information.
- **Requests rewritten** counts Claude request-level edits (native full-context mode or
  proxy) and OpenCode rewrites over observed requests.
  **Bash replacements** count native hook replies, not provider confirmations.
  Pi edits and context observations have their own counters.
- **Potential reductions** show native shadow estimates separately. Older request records
  don't distinguish shadow from skipped live plans, so those totals are labeled unapplied.
- **Insights** shows rule shares for attributed live edits, estimated tokens per edit
  and the proportion of observed live Bash stdout tokens removed. Native hook results
  have no per-rule breakdown. **Activity** searches and filters the latest 50 observations in range.
  Durations are local processing or planning time, not model latency.

Dates use UTC. Today, 7 days and 30 days include the current partial day. The 24-hour
view includes the current partial hour and 23 preceding UTC hours. All time groups
long histories into larger intervals. Focus or hover over a bar for an integration breakdown.
Trends compare completed hours against the same hours one day, seven days or thirty days
earlier. The current partial hour contributes to totals but not to the comparison. No trend
is shown for all time or without a positive baseline and corresponding observations.

## Settings

Choose system, dark or light appearance, change the refresh interval, or select manual
refresh. These preferences and the collapsed sidebar are saved for the current browser
origin. Use a fixed `--port` to reuse preferences across runs.

Turn off **Allow middle-line trimming** to limit native Bash compression to terminal
cleanup, repeat collapsing and JSON minification. The preference affects subsequent
calls using this build and the same data directory, without switching on live mode.

**Local storage** reports numeric ledger size and managed recovery and replay storage.
After confirmation, **Remove expired files** removes managed files older than 30 days.
This can break older recovery references. It leaves statistics and preferences intact.

## Controls and troubleshooting

| Control | Scope |
|---|---|
| Pause all | Global bypass, including explicit live sessions. Allow a moment for cached settings to refresh. |
| Resume | Same as `tokendefrag on`: the default returns to measure only. Explicit app preferences and session flags can resume optimization. |
| Claude Code | Claude Code CLI and Desktop local Code. Start a new session after changing the installation. |
| OpenCode | OpenCode V2 CLI and Desktop. Changes here affect only OpenCode, not Claude. |
| Pi and Codex | Pi uses launch flags. Codex is offline estimate-only. |

**Long conversations:** The Claude Code switch controls the standalone Bash integration.
For historical edits and summaries, see [native full-context mode](commands.md#native-full-context-mode).
It is enabled separately. Check `tokendefrag stats` for its completed step count.

**Advanced:** The optional `tokendefrag claude` launcher routes a CLI session through a
local proxy for history optimization. Neither desktop app requires it. The CLI commands
`tokendefrag live on` and `tokendefrag live off` still change both the launcher default
and OpenCode, replacing the OpenCode-only preference. They don't change the Claude Code hook.

CLI and Desktop can share one configuration. The dashboard doesn't infer a client from
server activity or inspect remote servers. Use it on the host that owns the settings and
`TOKENDEFRAG_HOME`. If a plugin has been edited or settings are invalid, inspect them
manually. The installer won't overwrite unrecognized plugin contents. When settings change
elsewhere, refresh before retrying. Existing v0.12.0 hooks don't write metrics; update the
binary they run and check `tokendefrag claude doctor`.

## Development and checks

Production assets are committed in `internal/dashboard/assets` for Go-only installations.
Edit `web/src`, then rebuild the assets before building the binary.

```sh
npm --prefix web ci
task build-web
task test-web
task test-dashboard
task test-e2e        # Chrome on macOS, CHROME_BIN, or Playwright Chromium
task bench-dashboard
```

For Playwright Chromium, run `npx playwright install chromium` in `web/`. Browser tests use
temporary directories and synthetic fixtures. `task demo-dashboard` also needs FFmpeg and
the Sharp dependency from `npm --prefix scripts ci --ignore-scripts`.
