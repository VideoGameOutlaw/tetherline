#!/bin/sh
# Fuzzes the packet decoder and the encode-decode round trip, each for the
# given time (default 30s). Runs from any directory.
set -eu
cd "$(dirname "$0")/.."
go test ./wire -run '^$' -fuzz '^FuzzDecode$' -fuzztime "${1:-30s}"
go test ./wire -run '^$' -fuzz '^FuzzRoundTrip$' -fuzztime "${1:-30s}"
