#!/usr/bin/env bash
# Checks a running app: the pages are there and Stockfish finds a mate in one.
set -euo pipefail
url="${1:-http://127.0.0.1:7071}"
for i in $(seq 60); do curl -fs "$url/api/state" >/dev/null && break; sleep 1; done
curl -fsS "$url/api/state" | grep -q '"engineError":""' || { echo "no engine" >&2; exit 1; }
curl -fsS "$url/" | grep -q '<title>'
answer=$(curl -fsS -m 90 -H 'Content-Type: application/json' -d '{"fen":"6k1/5ppp/8/8/8/8/8/R3K3 w - - 0 1"}' "$url/api/eval")
echo "$answer" | grep -q 'Ra8#' || { echo "unexpected answer: $answer" >&2; exit 1; }
echo "It works."
