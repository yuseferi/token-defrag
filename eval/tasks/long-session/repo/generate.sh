#!/usr/bin/env bash
# Writes 108 synthetic module specs (about 3.7k tokens each, under the trim
# threshold) in nine parts, about 400k tokens in all.
set -eu
words=(alpha beta gamma delta request response handler cache buffer index token session config router parser schema)
for n in $(seq 1 108); do
  part=$(( (n - 1) / 12 + 1 ))
  dir="modules/part$part"; mkdir -p "$dir"
  file=$(printf '%s/mod%02d.txt' "$dir" "$n")
  {
    printf 'module: module_%02d_%s\n' "$n" "${words[$((n % 16))]}"
    printf 'owner: team-%s\n\n' "${words[$(( (n * 5) % 16 ))]}"
    for line in $(seq 1 170); do
      printf 'line %03d: the %s stage forwards %s records to the %s layer with %d retries.\n' "$line" \
        "${words[$(( (n + line) % 16 ))]}" "${words[$(( (n * line) % 16 ))]}" "${words[$(( (line * 3) % 16 ))]}" $(( line % 5 ))
    done
  } > "$file"
done
