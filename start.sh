#!/bin/sh
set -eu
cd "$(dirname "$0")"
[ "$(id -u)" -ne 0 ] || { echo 'Run as your normal Ubuntu user, not root.'; exit 1; }
case "${1:-}" in ''|--install-firmware-helper) :;; *) echo 'Usage: ./start.sh [--install-firmware-helper]'; exit 2;; esac
if ! command -v lp >/dev/null || ! command -v lpstat >/dev/null || ! command -v pdfinfo >/dev/null; then
 sudo apt-get update
 sudo apt-get install -y cups-client poppler-utils
fi
if ! lpstat -r 2>/dev/null | grep -q 'scheduler is running'; then
 sudo service cups start
fi
if [ "${1:-}" = --install-firmware-helper ]; then
 if ! ./scripts/install-firmware-helper.sh; then
  echo 'Firmware helper setup or printer probe failed. Inspect the messages above.' >&2
  exit 1
 fi
fi
if [ "$(uname -m)" = x86_64 ] && [ -x bin/printhub-linux-amd64 ]; then
 exec ./bin/printhub-linux-amd64
fi
command -v go >/dev/null || { echo 'Go 1.22+ is required on non-amd64 systems'; exit 1; }
go build -trimpath -o bin/printhub .
exec ./bin/printhub
