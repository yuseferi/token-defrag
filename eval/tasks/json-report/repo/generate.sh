#!/usr/bin/env bash
# Writes issues.json: 400 synthetic issues, pretty-printed like most APIs.
set -eu
{
  printf '{\n  "total": 400,\n  "issues": [\n'
  for i in $(seq 1 400); do
    status=open; [ $((i % 3)) -eq 0 ] && status=closed
    label=feature; [ $((i % 7)) -eq 0 ] && label=blocker; [ $((i % 5)) -eq 0 ] && [ "$label" != blocker ] && label=bug
    sep=,; [ "$i" -eq 400 ] && sep=
    printf '    {\n      "id": "SYN-%d",\n      "title": "Synthetic issue number %d about the importer",\n      "status": "%s",\n      "labels": [\n        "%s",\n        "team-%d"\n      ],\n      "votes": %d\n    }%s\n' "$i" "$i" "$status" "$label" $((i % 4)) $((i * 7 % 50)) "$sep"
  done
  printf '  ]\n}\n'
} > issues.json
