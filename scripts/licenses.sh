#!/usr/bin/env bash
# Prints the licenses of everything that is built into the app.
set -euo pipefail
cd "$(dirname "$0")/.."

show() { # name, directory
  local found=0 f
  for f in "$2"/LICENSE* "$2"/LICENCE* "$2"/COPYING* "$2"/license* "$2"/NOTICE*; do
    [ -f "$f" ] || continue
    [ "$found" = 1 ] || printf '\n%s\n%s\n' "================================================================" "$1"
    found=1
    printf '\n'; cat "$f"; printf '\n'
  done
  [ "$found" = 1 ] || { echo "No license file for $1 in $2" >&2; exit 1; }
}

echo "chess-review contains the following work of others."
show "Go standard library" "$(go env GOROOT)"
for target in linux/amd64 darwin/arm64 windows/amd64; do
  GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}|{{.Dir}}{{end}}{{end}}' .
done | sort -u | while IFS='|' read -r name dir; do show "$name" "$dir"; done
for p in @fontsource-variable/nunito @lichess-org/chessground chess.js; do
  show "$p" "web/node_modules/$p"
done
