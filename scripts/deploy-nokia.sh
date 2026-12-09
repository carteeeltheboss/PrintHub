#!/bin/sh
set -eu
bundle=$(realpath "${1:-bin/nokia}")
: "${NOKIA_FIRMWARE:?Set NOKIA_FIRMWARE to your existing sihp1018.dl}"
project=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
socket="${NOKIA_SOCKET:-$HOME/.ssh/nokia.sock}"
[ -S "$socket" ]
[ -x "$bundle/printhub" ] && [ -x "$bundle/foo2zjs" ] && [ -r "$bundle/pdfjs/pdf.worker.mjs" ]
[ "$(wc -c < "$NOKIA_FIRMWARE")" -eq 129143 ]
local_stage=$(mktemp -d)
trap 'rm -rf "$local_stage"' EXIT
cp -R "$bundle" "$local_stage/release"
cp "$NOKIA_FIRMWARE" "$local_stage/sihp1018.dl"
cp "$project/scripts/nokia-control.sh" "$local_stage/"
cat > "$local_stage/install" <<'INSTALL'
set -eu
umask 077
base=/flash/printhub
[ ! -L "$base" ]
mkdir -p "$base/releases" "$base/state"
chgrp 99 "$base"
chmod 750 "$base"
chmod 755 "$base/releases"
chown 65534:99 "$base/state"
chmod 700 "$base/state"
stage=$(mktemp -d "$base/.stage.XXXXXX")
trap 'rm -rf "$stage"' EXIT
cd "$stage"
tar -xf -
release=releases/nokia-$(date +%Y%m%d%H%M%S)
[ ! -e "$base/$release" ] && [ "$(wc -c < sihp1018.dl)" -eq 129143 ]
[ -s release/pdfjs/pdf.worker.mjs ]
./release/printhub --self-check > /dev/null
(./release/foo2zjs -h 2>&1 || :) | grep -qi foo2zjs
chmod -R a+rX release
chmod 755 release release/printhub release/foo2zjs
mv release "$base/$release"
old=$(readlink "$base/current" || :)
if [ -n "$old" ]; then "$base/nokia-control.sh" stop; fi
if [ ! -f "$base/sihp1018.dl" ]; then
    chgrp 99 sihp1018.dl
    chmod 640 sihp1018.dl
    mv sihp1018.dl "$base/"
fi
install_script="$stage/nokia-control.sh"
chmod 750 "$install_script"
ln -sfn "$release" "$base/current"
if ! "$install_script" start; then
    if [ -n "$old" ]; then
        ln -sfn "$old" "$base/current"
        "$base/nokia-control.sh" start
    else
        rm "$base/current"
    fi
    exit 1
fi
mv "$install_script" "$base/nokia-control.sh"
if [ -n "$old" ]; then ln -sfn "$old" "$base/previous"; fi
INSTALL
remote=$(python3 -c 'import pathlib,shlex,sys; print("sh -c "+shlex.quote(pathlib.Path(sys.argv[1]).read_text()))' "$local_stage/install")
tar -C "$local_stage" -cf - release sihp1018.dl nokia-control.sh |
    timeout 90s ssh -T -S "$socket" -o ControlMaster=no -o BatchMode=yes -o ProxyCommand=false \
        "${NOKIA_USER:-ONTUSER}@${NOKIA_HOST:-192.168.1.254}" "$remote"
