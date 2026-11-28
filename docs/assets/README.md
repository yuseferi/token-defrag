# Documentation assets

The illustrations here are generated from hand-written SVG by
`scripts/render-assets.mjs` and `scripts/brand.mjs`, not captured from private
sessions.

- `logo-dark.svg`, `logo-light.svg`, `mark.svg` (and `mark.png`): the logo. The
  mark shows scattered fragments settling into compact rows.
- `demo.gif`: recorded with [vhs](https://github.com/charmbracelet/vhs) from
  `docs/demo.tape` by `task demo`. It shows how to enable live rewriting and
  the stats from the synthetic `noisy-build` eval against the mock API.
- `hero.png` and `social-preview.png` (1280x640, for the repository's social
  preview setting).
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
