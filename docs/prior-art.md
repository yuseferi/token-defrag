# Prior art and provenance

Third-party license notices are in [NOTICE](../NOTICE).

## CodeBurn

- Repository: https://github.com/getagentseal/codeburn
- **Commit studied:** `29c1de87bbf891d9275a0b9d4be97d04bade4ba9`
- Commit date: 2026-11-23T15:31:27+01:00
- License: MIT

The parser and provider documentation informed JSONL discovery, cache-write TTL
splitting, streaming-response deduplication, and API-equivalent cost labeling.
CodeBurn's README also informed TokenDefrag's documentation and screenshot style;
its prose and visual identity were not copied.

## JetBrains RTK benchmark

Source: https://blog.jetbrains.com/ai/2026/07/rtk-claude-code-token-savings/
(published July 2026; rtk v0.43.0, Claude Code 2.1.201, paired SkillsBench runs).

The reported result was **+7.6% median cost at low reasoning effort** and
approximately zero difference at high effort, not the advertised 60–90% saving.
Three measurement lessons directly shape this estimator:

1. Never compare a rewrite against raw output the agent had already truncated.
   TokenDefrag's baseline is the recorded request usage.
2. Price cached re-reads at their own rates, not uncached-input rates.
3. A tool's diff is not a bill. A paired eval using provider usage and pass
   rates can substantiate live savings and quality.
