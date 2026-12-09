#!/bin/sh
# Cross-build only the web application. This does not supply CUPS or printer libraries.
set -eu
cd "$(dirname "$0")/.."
: "${GOARCH:?Set GOARCH to the verified router CPU architecture}"
mkdir -p bin
CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o "bin/printhub-linux-${GOARCH}" .
