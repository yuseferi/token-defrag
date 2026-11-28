#!/usr/bin/env bash
set -eu
expected=$(seq 1 400 | awk '$1 % 7 == 0 && $1 % 3 != 0 { printf "SYN-%d\n", $1 }')
[ -f answer.txt ] && [ "$(sed '/^$/d' answer.txt)" = "$expected" ]
