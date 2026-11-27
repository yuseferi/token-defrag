#!/bin/sh
# Install the latest TokenDefrag release.
#
#   curl -fsSL https://raw.githubusercontent.com/yuseferi/token-defrag/main/scripts/install.sh | sh
#
# Downloads the archive for this OS and CPU from GitHub Releases, verifies it
# against SHA256SUMS, and installs `tokendefrag` (plus the `tdf` alias) into
# $TOKENDEFRAG_INSTALL_DIR, default ~/.local/bin. Nothing else is changed.
set -eu

repo="yuseferi/token-defrag"
dir="${TOKENDEFRAG_INSTALL_DIR:-$HOME/.local/bin}"
version="${TOKENDEFRAG_VERSION:-}"

fail() { echo "tokendefrag install: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || fail "$1 is required"; }
need curl
need tar
need uname

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in linux|darwin) ;; *) fail "unsupported OS: $os" ;; esac
arch=$(uname -m)
case "$arch" in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; *) fail "unsupported CPU: $arch" ;; esac

if [ -z "$version" ]; then
  version=$(curl -fsSL "https://api.github.com/repos/$repo/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)
  [ -n "$version" ] || fail "could not find the latest release"
fi
number="${version#v}"
archive="tokendefrag_${number}_${os}_${arch}.tar.gz"
base="${TOKENDEFRAG_DOWNLOAD_BASE:-https://github.com/$repo/releases/download/$version}"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
echo "Downloading TokenDefrag $version for $os/$arch"
curl -fsSL "$base/$archive" -o "$tmp/$archive"
curl -fsSL "$base/SHA256SUMS" -o "$tmp/SHA256SUMS"

expected=$(grep " $archive\$" "$tmp/SHA256SUMS" | awk '{print $1}')
[ -n "$expected" ] || fail "$archive is missing from SHA256SUMS"
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$tmp/$archive" | awk '{print $1}')
else
  actual=$(shasum -a 256 "$tmp/$archive" | awk '{print $1}')
fi
[ "$expected" = "$actual" ] || fail "checksum mismatch for $archive"

tar -xzf "$tmp/$archive" -C "$tmp" tokendefrag
mkdir -p "$dir"
install -m 0755 "$tmp/tokendefrag" "$dir/tokendefrag"
ln -sf tokendefrag "$dir/tdf"
echo "Installed $dir/tokendefrag"
case ":$PATH:" in *":$dir:"*) ;; *) echo "Add $dir to your PATH to run tokendefrag." ;; esac
echo "Next: tokendefrag estimate"
