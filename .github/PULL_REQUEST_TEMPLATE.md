## What and why

## Checklist

- [ ] `make check` passes (and `make test-plugin` if the OpenCode plugin changed)
- [ ] Requests still go out unchanged when the new code fails (proxy, plugin, engine)
- [ ] Reports and the ledger stay numeric; no content, paths, or credentials
- [ ] `make bench` re-run and committed if rules or accounting changed, with the reason in this description
- [ ] `CHANGELOG.md` updated for user-visible changes
- [ ] No real prompts, code, transcripts, or private data in fixtures, tests, or screenshots
