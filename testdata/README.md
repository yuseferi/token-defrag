# Synthetic fixtures

All JSONL entries under `projects/` were authored for TokenDefrag's tests.
They contain no real source code, user prompts, credentials, repository names,
or model responses. Model IDs and usage numbers exercise pricing and replay.
The long tool result is deliberately repetitive synthetic text.

The fixture has three recorded API calls, a large tool result, and a new user
prompt. Its usage numbers are chosen to make pricing and cache-read accounting
easy to verify by hand.
