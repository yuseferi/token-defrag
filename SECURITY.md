# Security policy

TokenDefrag reads local agent history, and in shadow mode sits on the request
path of Claude Code (a loopback proxy) and OpenCode (a plugin). It makes no
model requests of its own and has no telemetry.

## Report a vulnerability

Open a [private GitHub security advisory](https://github.com/yuseferi/token-defrag/security/advisories/new)
rather than a public issue. Include the affected version or commit, the impact,
and a minimal synthetic reproduction. Never include real prompts, source code,
transcripts, access keys, session tokens, or personal data.

## What counts as a security issue

- Any way for the proxy or plugin to change, drop, or delay a request, or to
  send it anywhere other than the agent's configured upstream.
- Credentials, prompts, code, tool output, or paths reaching stdout, reports,
  or `~/.tokendefrag`.
- The proxy accepting requests from anything other than the local agent
  (foreign `Host` headers, browser `Origin` requests).
- The OpenCode reader touching any database table other than the session and
  message tables, or opening the database for writing.
- `purge` deleting anything outside `~/.tokendefrag`.

See [docs/privacy.md](docs/privacy.md) for the full storage and privacy contract.
