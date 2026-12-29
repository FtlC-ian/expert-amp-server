#!/usr/bin/env bash
# Usage: verify-winres.sh <windows.exe> <VERSION>
# Extracts the PE version resource with pinned go-winres and compares it with
# the values packaging/tools/winversion derives from VERSION.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
exe="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
(cd "$ROOT" && GOFLAGS="${GOFLAGS:-} -mod=readonly" go tool go-winres extract --dir "$tmp/out" "$exe" >/dev/null)
(cd "$ROOT" && go run ./packaging/tools/winversion -version "$2" -verify "$tmp/out/winres.json")
