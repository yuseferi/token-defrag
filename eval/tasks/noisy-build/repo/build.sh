#!/usr/bin/env bash
# A deliberately noisy build: colour codes, progress redraws, repeated warnings.
set -u
for step in $(seq 1 60); do
  for p in 0 25 50 75 100; do printf '\r\033[2K\033[36mfetching\033[0m module-%02d [%3d%%]' "$step" "$p"; done
  printf '\n'
  for i in $(seq 1 30); do printf '\033[32m[%04d/1800]\033[0m compiling pkg/module-%02d/file-%02d.o\n' $(( (step-1)*30+i )) "$step" "$i"; done
  for r in $(seq 1 8); do printf '\033[33mwarning:\033[0m deprecated flag -legacy in module-%02d.yaml\n' "$step"; done
done
printf 'running tests\n'
go test ./... 2>&1
