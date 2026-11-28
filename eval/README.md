# Eval tasks

Each directory is one task for `tokendefrag eval run`:

- `task.yaml`: the prompts, an optional `setup` command, the `check` that decides
  pass or fail, and a `mock` script that the offline mock model plays.
- `repo/`: the starting files. Every attempt gets a fresh copy.
- `mock/`: files the mock script may copy in. Never part of the working copy, so
  a real agent cannot see them.

Everything here is synthetic. Add a task when you can describe a cost pattern it
exercises and a check that a correct solution passes.
