![TokenDefrag for Claude Code and OpenCode, on the command line and desktop](docs/assets/hero.png)

# TokenDefrag

TokenDefrag shortens noisy tool output before your coding agent sends it to the model.
It collapses repeated lines, keeps detected diagnostics and saves the original locally for recovery.
It runs on your machine without telemetry or extra model calls.

[![CI](https://github.com/yuseferi/token-defrag/actions/workflows/ci.yml/badge.svg)](https://github.com/yuseferi/token-defrag/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/yuseferi/token-defrag?color=69e5bd)](https://github.com/yuseferi/token-defrag/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-69e5bd)](LICENSE)

[Quick start](#quick-start) · [Dashboard](#local-dashboard) · [Results](#results) · [How it works](#how-it-works) · [Privacy](#private-by-design)

## Quick start

Install with Homebrew on macOS:

```sh
brew install --cask yuseferi/tap/tokendefrag
```

Or download a [macOS or Linux binary](https://github.com/yuseferi/token-defrag/releases/latest)
or run `go install github.com/yuseferi/token-defrag/cmd/tokendefrag@latest`.

**Want to see what you could save first?** Run `tokendefrag estimate --since 7d`.
It reads local Claude Code, OpenCode, Codex CLI and Pi history without changing it.
Codex CLI supports estimates only.

### Local dashboard

Run `tokendefrag dashboard` to see trends, inspect recent activity and manage integrations
in your browser. The dashboard runs on your computer and is optional.
For this development branch, build with `task build` and run `bin/tokendefrag dashboard`.

[![TokenDefrag dashboard with synthetic example data](docs/assets/dashboard.png)](docs/dashboard.md)

[Dashboard guide and walkthrough](docs/dashboard.md) · Screenshot uses synthetic data.

### Choose your agent

Start in **shadow mode** to leave tool results unchanged. Choose **live mode** to shorten them.
Live rewriting is experimental and can omit useful lines.

| Agent | Setup | Enable live mode |
|---|---|---|
| [Claude Code CLI or Claude Desktop](#save-tokens-in-claude-code) | `tokendefrag claude install-hooks` | `tokendefrag claude install-hooks --live` |
| [OpenCode CLI or OpenCode Desktop](#reduce-token-cost-in-opencode) | `tokendefrag opencode install` | `tokendefrag live on` |
| [Pi](plugins/pi/README.md) (Anthropic route) | `tokendefrag pi --shadow` | `tokendefrag pi --live` |

![Walkthrough: set up Claude Desktop and OpenCode Desktop, then see a repeated log shortened in a CLI example.](docs/assets/demo.gif)

### Save tokens in Claude Code

**Choose the scope first.** The standard hook below only shortens Bash output. For long
conversations, this branch also has an experimental **full-context mode** that can shorten
other tool results and summarize older turns. With a build of this checkout, run:

```sh
bin/tokendefrag claude --native --live
```

Claude still makes its own API requests. This mode processes the full request body locally
and may omit details. **Use the standard Bash hook for Desktop**; the full-context plugin
didn't produce a verified rewrite in our in-app test. [Setup and limitations](docs/commands.md#native-full-context-mode)
· [Long-session comparison](docs/eval.md#native-full-context-comparison)

#### Standard Bash hook

With **v0.12.0 or later**, install the native Bash hook once. Launch `claude` as usual
or start a new **Claude Desktop → Code → Local** session. No alias or extra API key is needed.
Desktop Chat and Cowork aren't covered.

Run `tokendefrag claude doctor` to inspect user settings and `/hooks` in Claude Code to
check that the hook loaded. The hook handles Bash stdout only. On this development branch,
`tokendefrag stats` separates potential shadow reductions from live replacements. Released
v0.12.0 reports hook estimates only on stderr, which Claude may hide.

To return to shadow mode, run `tokendefrag claude install-hooks` without `--live`.
To remove the hook, run `tokendefrag claude uninstall-hooks`. Start a new session after changes.

### Reduce token cost in OpenCode

The V2 plugin shortens fresh text results and failed shell logs while keeping the exit status.
Run `tokendefrag stats --since 1d` after a session to see activity.

In the dashboard, use **Integrations → OpenCode → Optimize** to change only OpenCode.
The [global CLI controls](docs/commands.md#optional-claude-cli-proxy) reset this preference
but don't change the native Claude hook. To remove the plugin, run `tokendefrag opencode uninstall`.

#### OpenCode Desktop

Install once if Desktop and the CLI share the same local server configuration.
For a remote server, install the plugin on the server host under the account running
OpenCode. [Setup and troubleshooting](plugins/opencode/README.md#opencode-desktop)

## Results

On a noisy build task, OpenCode used **28.4% fewer prompt tokens** with TokenDefrag.
A repeat used **28.0% fewer**. All four runs found the diagnostic and fixed the build.
Plan usage fell in the first comparison and rose in the second because the mix of cached
and uncached input changed. [Hosted test results](docs/eval.md#real-agent-results)

In [macOS desktop tests](docs/eval.md#desktop-smoke-tests), Claude Desktop and OpenCode Desktop
both found a hidden diagnostic in a repetitive log. We verified recovery of the original
output in both apps. These tests used a project-scoped Claude hook and OpenCode's local server.

The offline planner estimated **46.5% lower API cost** on the [standard synthetic benchmark](docs/benchmarks.md)
and **26.6% lower** on the [extended benchmark](docs/benchmarks-extended.md).
These are simulated workloads, not measured bills. [How estimates work](docs/estimate-method.md)

## How it works

TokenDefrag shortens tool output locally before your agent sends it to the model.
Your agent keeps its existing sign-in and provider connection.

![Claude Code shortens Bash output, OpenCode shortens text results and failed logs, and Pi shortens supported text results.](docs/assets/architecture.png)

[Architecture](docs/design.md) · [Editable diagram](docs/assets/architecture.excalidraw) · [Evaluation methods](docs/eval.md)

## Private by design

Live mode can save tool output containing secrets. Recovery files and local statistics
live in `~/.tokendefrag` by default. The Claude hook includes the recovery path in the
result sent to the model. [What stays local](docs/privacy.md)

- `tokendefrag off` bypasses processing. `tokendefrag on` restores global shadow mode and
  resumes the native Claude hook in its installed mode, which may be live.
- `tokendefrag purge --yes` deletes the default data directory, including recovery files.
  It doesn't uninstall hooks or plugins.

## Documentation

- [Command reference and advanced options](docs/commands.md)
- [OpenCode plugin](plugins/opencode/README.md) and [Pi extension](plugins/pi/README.md)
- [Contributing](CONTRIBUTING.md), [security reporting](SECURITY.md) and [code of conduct](CODE_OF_CONDUCT.md)
- [Changelog](CHANGELOG.md), [prior art](docs/prior-art.md) and [credits](NOTICE)

## License

[MIT](LICENSE) © [Yusef Mohamadi](https://github.com/yuseferi). TokenDefrag is independent of Anthropic and OpenCode.
