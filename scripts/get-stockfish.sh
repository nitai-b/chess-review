#!/usr/bin/env bash
# Downloads the official Stockfish release, checks it against a pinned hash and
# installs it where chess-review looks for it.
set -euo pipefail

version=sf_19
case "$(uname -m)" in
  x86_64)  asset=stockfish-linux-x86-64-universal.tar.gz
           sha=9defc0d4e55d49c65a6d042f3e571a39fcea499ade6dbe741b53b8c65e03611f ;;
  aarch64) asset=stockfish-linux-arm64-universal.tar.gz
           sha=fe26cfd1d9db4c8af3d21e24d9ff34cacb31c1f940085a7583da11796f2bac01 ;;
  *) echo "No pinned Stockfish build for $(uname -m); install it yourself and pass -engine" >&2; exit 1 ;;
esac

dest="${XDG_DATA_HOME:-$HOME/.local/share}/chess-review"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

curl -fL --progress-bar -o "$tmp/sf.tar.gz" \
  "https://github.com/official-stockfish/Stockfish/releases/download/$version/$asset"
echo "$sha  $tmp/sf.tar.gz" | sha256sum -c -
mkdir "$tmp/x"
tar -xzf "$tmp/sf.tar.gz" -C "$tmp/x"
bin=$(find "$tmp/x" -type f -name 'stockfish*' -perm -u+x | head -1)
[ -n "$bin" ] || { echo "No engine binary in the archive" >&2; exit 1; }
install -Dm755 "$bin" "$dest/stockfish"
echo "Installed $dest/stockfish"
