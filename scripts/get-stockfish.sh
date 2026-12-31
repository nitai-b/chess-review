#!/usr/bin/env bash
# Downloads the official Stockfish release and checks it against a pinned hash.
#
#   get-stockfish.sh                  installs it where chess-review looks for it
#   get-stockfish.sh <system> <dir>   puts it in a directory together with its
#                                     license and source, to be passed on
set -euo pipefail

version=sf_19
system="${1:-linux-$(uname -m)}"
case "$system" in
  linux-x86_64|linux-amd64)
    asset=stockfish-linux-x86-64-universal.tar.gz
    sha=9defc0d4e55d49c65a6d042f3e571a39fcea499ade6dbe741b53b8c65e03611f ;;
  linux-aarch64|linux-arm64)
    asset=stockfish-linux-arm64-universal.tar.gz
    sha=fe26cfd1d9db4c8af3d21e24d9ff34cacb31c1f940085a7583da11796f2bac01 ;;
  darwin-*)
    asset=stockfish-macos-universal.tar.gz
    sha=a1f0e3bcc5a6927a11fe6fc8e54a779754645f3c2bae2cf13420fd1957adaa77 ;;
  windows-amd64)
    asset=stockfish-windows-x86-64-universal.zip
    sha=3c8bf1f9ea66a09350a40df4f632288285ac206d99f33ab5842c408fc30b48a7 ;;
  *) echo "No pinned Stockfish build for $system; install it yourself and pass -engine" >&2; exit 1 ;;
esac

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

curl -fL --progress-bar -o "$tmp/$asset" \
  "https://github.com/official-stockfish/Stockfish/releases/download/$version/$asset"
if command -v sha256sum >/dev/null; then sum=(sha256sum); else sum=(shasum -a 256); fi
echo "$sha  $tmp/$asset" | "${sum[@]}" -c -
mkdir "$tmp/x"
case "$asset" in
  *.zip) unzip -q "$tmp/$asset" -d "$tmp/x" ;;
  *) tar -xzf "$tmp/$asset" -C "$tmp/x" ;;
esac
from="$tmp/x/stockfish"
bin="$from/${asset%.tar.gz}"
[[ "$asset" == *.zip ]] && bin="$from/${asset%.zip}.exe"
[ -f "$bin" ] || { echo "No engine binary in the archive" >&2; exit 1; }

if [ $# -ge 2 ]; then
  mkdir -p "$2"
  name=stockfish
  [[ "$bin" == *.exe ]] && name=stockfish.exe
  cp "$bin" "$2/$name"
  chmod 755 "$2/$name"
  cp -r "$from/Copying.txt" "$from/AUTHORS" "$from/src" "$2/"
else
  dest="${XDG_DATA_HOME:-$HOME/.local/share}/chess-review"
  [[ "$system" == darwin-* ]] && dest="${XDG_DATA_HOME:-$HOME/Library/Application Support}/chess-review"
  mkdir -p "$dest"
  install -m755 "$bin" "$dest/stockfish"
  echo "Installed $dest/stockfish"
fi
