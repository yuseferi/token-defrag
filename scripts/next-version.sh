#!/usr/bin/env bash
# Prints the next release version from Conventional Commit messages since the
# latest v* tag, or nothing when no commit warrants a release.
#
#   feat:                      minor bump
#   fix: / perf:               patch bump
#   type!: or BREAKING CHANGE  major bump (minor while the version is 0.x)
#   anything else              no release (docs, chore, ci, test, refactor, ...)
set -euo pipefail

latest=$(git describe --tags --abbrev=0 --match 'v[0-9]*' 2>/dev/null || true)
if [ -z "$latest" ]; then
  range=HEAD
  latest=v0.0.0
else
  range="$latest..HEAD"
fi

bump=none
rank() { case "$1" in major) echo 3 ;; minor) echo 2 ;; patch) echo 1 ;; *) echo 0 ;; esac; }
raise() { [ "$(rank "$1")" -gt "$(rank "$bump")" ] && bump=$1 || true; }

while IFS= read -r -d $'\x1e' commit; do
  commit=${commit#$'\n'}
  subject=${commit%%$'\n'*}
  if printf '%s' "$commit" | grep -qE '^BREAKING[ -]CHANGE:' || printf '%s' "$subject" | grep -qE '^[a-z]+(\([^)]*\))?!:'; then
    raise major
  elif printf '%s' "$subject" | grep -qE '^feat(\([^)]*\))?:'; then
    raise minor
  elif printf '%s' "$subject" | grep -qE '^(fix|perf)(\([^)]*\))?:'; then
    raise patch
  fi
done < <(git log --format='%B%x1e' "$range")

[ "$bump" = none ] && exit 0

IFS=. read -r major minor patch <<<"${latest#v}"
patch=${patch%%-*}
if [ "$bump" = major ] && [ "$major" -eq 0 ]; then
  bump=minor
fi
case "$bump" in
  major) major=$((major + 1)); minor=0; patch=0 ;;
  minor) minor=$((minor + 1)); patch=0 ;;
  patch) patch=$((patch + 1)) ;;
esac
echo "v$major.$minor.$patch"
