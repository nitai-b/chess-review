#!/usr/bin/env bash
# Builds the archives of a release into dist/. The site has to be built first.
set -euo pipefail
cd "$(dirname "$0")/.."
version="${1:?give a version}"
export CGO_ENABLED=0

rm -rf dist
mkdir -p dist/work
./scripts/licenses.sh > dist/work/THIRD-PARTY-LICENSES.txt

for target in linux-amd64:linux-x86-64 linux-arm64:linux-arm64 darwin-arm64:macos-apple-silicon darwin-amd64:macos-intel windows-amd64:windows-x86-64; do
  system="${target%:*}" name="chess-review-$version-${target#*:}"
  dir="dist/work/$name"
  mkdir -p "$dir"
  exe=chess-review
  [[ "$system" == windows-* ]] && exe=chess-review.exe
  GOOS="${system%-*}" GOARCH="${system#*-}" go build -trimpath -ldflags="-s -w -X main.version=$version" -o "$dir/$exe" .
  ./scripts/get-stockfish.sh "$system" "$dir/stockfish"
  cp LICENSE dist/work/THIRD-PARTY-LICENSES.txt "$dir/"
  sed "s/VERSION/$version/" scripts/release-readme.txt > "$dir/README.txt"
  if [[ "$system" == windows-* ]]; then
    (cd dist/work && zip -qr "../$name.zip" "$name")
  else
    tar -czf "dist/$name.tar.gz" -C dist/work "$name"
  fi
done
rm -r dist/work
(cd dist && sha256sum chess-review-* > SHA256SUMS)
ls -l dist
