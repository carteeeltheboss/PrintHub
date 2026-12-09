#!/bin/sh
set -eu
cd "$(dirname "$0")"
user=$(id -un)
case "$user" in ''|*[!a-zA-Z0-9_-]*) echo 'Unsupported username'; exit 1;; esac
[ "$user" != root ] || { echo 'Run as your normal WSL user, not root'; exit 1; }
# Root-owned helper with an exact, no-argument sudoers permission. Never run the web app as root.
sudo install -o root -g root -m 0755 hp1018-init /usr/local/sbin/printhub-hp1018-init
rule=$(mktemp)
trap 'rm -f "$rule"' EXIT HUP INT TERM
printf '%s ALL=(root) NOPASSWD: /usr/local/sbin/printhub-hp1018-init ""\n' "$user" > "$rule"
sudo visudo -cf "$rule"
sudo install -o root -g root -m 0440 "$rule" /etc/sudoers.d/printhub-hp1018
printf 'Firmware helper installed. Testing now...\n'
sudo -n /usr/local/sbin/printhub-hp1018-init
