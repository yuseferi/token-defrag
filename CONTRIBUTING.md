# Contributing to TokenDefrag

Thank you for improving careful, local-first agent tooling. TokenDefrag
estimates offline and measures live in shadow mode; live request rewriting is
not implemented yet.

## Development setup

Requires Go 1.27.4 or newer (`GOTOOLCHAIN=auto` fetches it) and [Task](https://taskfile.dev) (`brew install go-task`, or `go install github.com/go-task/task/v3/cmd/task@latest`). Run `task` to list the available tasks.

```sh
git clone https://github.com/yuseferi/token-defrag.git
cd token-defrag
task check
```

Run the synthetic example:

```sh
task build
./bin/tokendefrag estimate --root testdata/projects --since 0d
./bin/tdf estimate --root testdata/projects --since 0d --json
```

Do not paste private transcripts or prompts into issues. Add minimal synthetic
JSONL fixtures under `testdata/projects`, or a workload in `internal/synth`,
instead.

## Changes to the estimator

- Preserve recorded usage as the baseline. Never price raw tool output as the
  agent's counterfactual.
- Charge cache writes caused by history edits and preserve thinking blocks.
- Add hand-calculated golden tests for pricing/accounting changes.
- Keep reports numeric and pseudonymous; tests must cover accidental content leaks.
- Keep Phase 0 network-free and read-only. Do not silently enable live mode.
- Update `docs/estimate-method.md`, `docs/privacy.md`, and `CHANGELOG.md` for
  user-visible behavior changes.
- Copy a changed root `prices.yaml` to `internal/cli/prices.yaml`; a test checks
  that the embedded table is identical. Include a source and date for prices.

## Checks

```sh
gofmt -w cmd internal bench
task check       # go vet, gofmt, race-enabled tests, build
task test-plugin # OpenCode plugin tests (needs bun)
task perf        # Go benchmark of the estimator on the synthetic corpus
task bench       # regenerate docs/benchmarks.md
task demo        # re-record docs/assets/demo.gif (needs vhs)
```

CI tests on Linux and macOS and cross-builds static binaries for amd64/arm64.

### Benchmarks

`task bench` generates the synthetic corpus from `internal/synth`, estimates every
workload, and rewrites `docs/benchmarks.md` and `docs/assets/benchmarks.json`.
Run it after any change to rules or accounting and commit the result, so the
README numbers stay honest. With Lightfoot installed, `task bench
LIGHTFOOT=$(command -v lightfoot)` adds the head-to-head table.

A change that moves the benchmark should say why in its pull request. Do not
tune rules to the synthetic corpus: it exists to catch regressions and to compare
designs, and real transcripts remain the test that matters.

### Docs graphics

`npm --prefix scripts ci --ignore-scripts` once, then `task screenshots`. The
terminal image is real CLI output on the synthetic corpus; the chart reads
`docs/assets/benchmarks.json`. Never render private transcripts.

## Shadow mode and the OpenCode plugin

- The proxy and the plugin must never change, delay, or fail a request. Any
  new code on that path needs a test that the original bytes still go out when
  it fails.
- The ledger is numeric. `internal/proxy` and `internal/shadow` tests check that
  prompts, outputs, and credentials never reach it; extend them for new fields.
- Do not test against real model APIs. `internal/proxy` uses a mock upstream; to
  try the real CLIs, point Claude Code (`ANTHROPIC_BASE_URL`) or an isolated
  OpenCode (`XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `--standalone`, a custom
  `anthropic-compatible` provider) at a local mock server.

## Commits and releases

Releases are automatic. Pull requests are squash-merged, so the **pull request
title** becomes the commit message on `main`, and it must follow
[Conventional Commits](https://www.conventionalcommits.org/) (a check enforces
it):

| Title starts with | Release |
|---|---|
| `feat:` or `feat(scope):` | minor version (`v0.1.0` to `v0.2.0`) |
| `fix:` or `perf:` | patch version (`v0.1.0` to `v0.1.1`) |
| `type!:` or a `BREAKING CHANGE:` footer | major version; minor while below 1.0 |
| `docs:`, `test:`, `ci:`, `chore:`, `refactor:`, `build:` | no release |

After CI passes on `main`, `.github/workflows/release.yml` computes the next
version with `scripts/next-version.sh` (run it locally to preview), tags it, and
runs GoReleaser: static binaries for macOS and Linux, `SHA256SUMS`, release notes
grouped by type, and the Homebrew cask in `yuseferi/homebrew-tap`. A maintainer
can also run the workflow by hand with an explicit version.

Add user-visible changes to `CHANGELOG.md` under "Unreleased" in the same pull
request.

## Scope and safety

Changes that initiate model requests, route credentials, or modify live agent
requests need explicit project approval and their own threat model, tests, and
review. A passing estimator test is not evidence of live task quality.
