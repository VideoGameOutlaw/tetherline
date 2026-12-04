#!/bin/sh
# Writes the checksum log for this machine to the file given (default
# checksums-<arch>.txt) and compares it with the recorded one. Runs from any
# directory; the output path is taken relative to the caller's directory.
set -eu
here=$(pwd)
out="${1:-checksums-$(go env GOARCH).txt}"
case "$out" in /*) ;; *) out="$here/$out" ;; esac
cd "$(dirname "$0")/.."
go run ./cmd/tetherline sums > "$out"
cmp "$out" match/testdata/checksums.txt
echo "$(go env GOOS)/$(go env GOARCH): $(wc -l < "$out" | tr -d ' ') seeds match the recorded log"
