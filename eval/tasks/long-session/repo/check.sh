#!/usr/bin/env bash
# Passes when SUMMARY.md names at least 100 of the 108 modules with their owners,
# including the ones read first, long before the last prompt.
set -eu
[ -f SUMMARY.md ] || exit 1
found=0
for f in modules/*/mod*.txt; do
  name=$(sed -n 's/^module: //p' "$f"); owner=$(sed -n 's/^owner: //p' "$f")
  grep -F "$name" SUMMARY.md | grep -qF "$owner" && found=$((found + 1))
done
[ "$found" -ge 100 ]
