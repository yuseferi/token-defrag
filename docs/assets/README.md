# Documentation assets

The illustrations here are generated from hand-written SVG by
`scripts/render-assets.mjs` and `scripts/brand.mjs`, not captured from private
sessions.

- `logo-dark.svg`, `logo-light.svg`, `mark.svg` (and `mark.png`): the logo. The
  mark shows scattered fragments settling into compact rows.
- `demo.gif`: recorded with [vhs](https://github.com/charmbracelet/vhs) from
  `docs/demo.tape` by `task demo` (requires VHS, OpenCode V2 and Python 3).
  The Claude Code proxy stats come from the scripted `noisy-build` eval. The
  OpenCode stats come from an isolated CLI session whose local mock provider
  verifies that the tool result was shortened before dispatch.
- `hero.png` and `social-preview.png` (1280x640, for the repository's social
  preview setting).
- `structured.gif`: 18-second loop showing excerpts from the JSON, grep and read
  fixtures. `node scripts/render-structured.mjs` runs the Go quality tests to get
  token estimates, draws the frames with Sharp and encodes the GIF with FFmpeg.
  Run from the repository root with FFmpeg on `PATH` and the dependencies below.
- `concept-rereading.png`, `concept-defrag.png`, `concept-frozen.png`, and
  `architecture.png`: illustrations, labelled as such where they show numbers.

- `estimate.txt` is real `tokendefrag estimate` output on the synthetic benchmark
  corpus, and `estimate.png` renders it with a `SYNTHETIC BENCHMARK CORPUS` label.
- `benchmarks.json` is written by `task bench`; `benchmark.png` charts it.

To regenerate, install the isolated development dependency once
(`npm --prefix scripts ci --ignore-scripts`), then run `task bench` and
`task screenshots`. The images need no external image service and work on
GitHub's light and dark themes. Do not replace them with screenshots of real
transcripts, project names, code, credentials, or prompts.
