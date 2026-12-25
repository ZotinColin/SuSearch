#!/bin/sh
# Run from any directory. Only the Go toolchain is required.
set -eu
cd "$(dirname "$0")"
export CGO_ENABLED=0 GOARCH=amd64
export GOMAXPROCS="${GOMAXPROCS:-2}" GOMEMLIMIT="${GOMEMLIMIT:-384MiB}"
mkdir -p dist
case "${1:-windows}" in
  windows)
    trap 'rm -f resources_windows_amd64.syso' EXIT
    go generate -buildvcs=false .
    GOOS=windows go build -buildvcs=false -trimpath -p 1 -ldflags='-s -w -H=windowsgui' -o dist/ZColin_SuSearch.exe .
    ;;
  linux)
    GOOS=linux go build -buildvcs=false -trimpath -p 1 -ldflags='-s -w' -o dist/SuSearch-cli-linux-x64 .
    ;;
  *)
    echo "Usage: $0 [windows|linux]" >&2
    exit 2
    ;;
esac
