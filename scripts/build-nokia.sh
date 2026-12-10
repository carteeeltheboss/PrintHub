#!/bin/sh
set -eu
: "${FOO2ZJS_SRC:?Set FOO2ZJS_SRC to an OpenPrinting/foo2zjs checkout}"
: "${MIPSEL_CC:?Set MIPSEL_CC to a static-capable MIPS32r2 little-endian soft-float C compiler}"
out=$(realpath -m "${1:-bin/nokia}")
cd "$(dirname "$0")/.."
mkdir -p "$out/pdfjs"
build=$(mktemp -d)
trap 'rm -rf "$build"' EXIT
pdfjs=6.5.438
if [ -n "${PDFJS_TARBALL:-}" ]; then
    archive=$(realpath "$PDFJS_TARBALL")
else
    archive="$build/$(npm pack "pdfjs-dist@$pdfjs" --silent --pack-destination "$build")"
fi
integrity='vg8Pw1x+AFKy4AMDvhuWl5cOYV8d698UoEANoFFhc79hqXDnZQqnOXoxw3HG907WHOg1JYOvLhP756boddFxpA=='
actual=$(openssl dgst -sha512 -binary "$archive" | openssl base64 -A)
[ "$actual" = "$integrity" ] || { echo 'Unexpected PDF.js archive checksum' >&2; exit 1; }
tar -xf "$archive" -C "$build" package/legacy/build/pdf.mjs package/legacy/build/pdf.worker.mjs \
    package/LICENSE package/cmaps package/iccs package/standard_fonts package/wasm
cp "$build"/package/legacy/build/pdf*.mjs "$out/pdfjs/"
cp "$build/package/LICENSE" "$out/pdfjs/"
cp -R "$build"/package/cmaps "$build"/package/iccs "$build"/package/standard_fonts "$build"/package/wasm "$out/pdfjs/"
CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat go build -trimpath -ldflags='-s -w' -o "$out/printhub" .
mkdir -p "$out/licenses"
for dependency in github.com/OpenPrinting/goipp github.com/miekg/dns golang.org/x/net golang.org/x/sys; do
    dependency_dir=$(go list -m -f '{{.Dir}}' "$dependency")
    cp "$dependency_dir/LICENSE" "$out/licenses/$(basename "$dependency").LICENSE"
done
"$MIPSEL_CC" -static -fno-pie -no-pie -s -Os -march=mips32r2 -msoft-float -o "$out/foo2zjs" \
    "$FOO2ZJS_SRC/foo2zjs.c" "$FOO2ZJS_SRC/jbig.c" "$FOO2ZJS_SRC/jbig_ar.c"
cp "$FOO2ZJS_SRC/COPYING" "$out/foo2zjs-COPYING"
printf 'Source: https://github.com/OpenPrinting/foo2zjs\nCommit: %s\n' \
    "$(git -C "$FOO2ZJS_SRC" rev-parse HEAD)" > "$out/foo2zjs-source.txt"
