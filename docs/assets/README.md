# Documentation assets

The illustrations use local SVG rendering and synthetic fixtures. No private session data
is needed to regenerate them.

- `logo-dark.svg`, `logo-light.svg`, `mark.svg` (and `mark.png`): the logo. The
  mark shows scattered fragments settling into compact rows.
- `demo.gif` and `hook-comparison.png`: run `task demo-hook` with the Claude CLI,
  Python 3, FFmpeg and the Node dependency below. `scripts/render-hook.mjs` illustrates
  Claude Desktop local Code and OpenCode Desktop setup, then reads CLI character counts
  from the [local mock test](../eval.md#native-bash-hook).
  The GIF is a walkthrough. Only the chart and final counts depend on the test output.
- `proxy-demo.gif`: recorded with [vhs](https://github.com/charmbracelet/vhs) from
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
- `architecture.excalidraw` is the editable Drawchi-derived source of `architecture.png`.
  `scripts/brand.mjs` draws its rectangles, horizontal arrows and text. Keep the layout
  within 1470 × 740 and run `node scripts/render-assets.mjs` after editing.
- `concept-rereading.png`, `concept-defrag.png` and `concept-frozen.png` illustrate the planner.

- `estimate.txt` is real `tokendefrag estimate` output on the synthetic benchmark
  corpus, and `estimate.png` renders it with a `SYNTHETIC BENCHMARK CORPUS` label.
- `benchmarks.json` is written by `task bench`; `benchmark.png` charts it.

To regenerate, install the isolated development dependency once
(`npm --prefix scripts ci --ignore-scripts`), then run `task bench` and
`task screenshots`. The images need no external image service and work on
GitHub's light and dark themes. Do not replace them with screenshots of real
transcripts, project names, code, credentials, or prompts.
