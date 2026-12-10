#!/bin/sh
set -eu
base=/flash/printhub
pidfile=/tmp/printhub-nokia.pid
logfile=/tmp/printhub-nokia.log

running() {
    [ -r "$pidfile" ] || return 1
    pid=$(cat "$pidfile")
    case "$pid" in ''|*[!0-9]*) return 1 ;; esac
    [ "$pid" -gt 1 ] || return 1
    binary=$(readlink "/proc/$pid/exe" 2>/dev/null) || return 1
    case "$binary" in "$base"/releases/*/printhub) return 0 ;; *) return 1 ;; esac
}

case "${1:-}" in
start)
    if running; then echo "PrintHub already running (PID $pid)"; exit 0; fi
    exe=$(readlink -f "$base/current/printhub")
    case "$exe" in "$base"/releases/*/printhub) ;; *) exit 1 ;; esac
    [ -x "$exe" ]
    export PRINTHUB_BACKEND=nokia PRINTHUB_HOME="$base"
    export PRINTHUB_ADDR=192.168.1.254:8088 PRINTHUB_LAN=192.168.1.0/24
    export PRINTHUB_HOST_ALIAS=printer.lan
    export PRINTHUB_ENCODER="${exe%/*}/foo2zjs" PRINTHUB_PDFJS="${exe%/*}/pdfjs"
    export GOMAXPROCS=1 GOMEMLIMIT=48MiB
    [ -d /tmp/printhub-nokia-spool ] || { mkdir -m 700 /tmp/printhub-nokia-spool; chown 65534:99 /tmp/printhub-nokia-spool; }
    export PRINTHUB_TMP=/tmp/printhub-nokia-spool
    for spool in "$PRINTHUB_TMP"/printhub-*; do
        if [ -d "$spool" ] && [ ! -L "$spool" ]; then rm -rf "$spool"; fi
    done
    umask 077
    nohup start-stop-daemon -S -N 10 -c 65534:99 -x "$exe" </dev/null >"$logfile" 2>&1 &
    echo "$!" > "$pidfile"
    sleep 2
    if ! running; then cat "$logfile" >&2; rm -f "$pidfile"; exit 1; fi
    echo "PrintHub running (PID $pid)"
    ;;
stop)
    if running; then
        kill -TERM "$pid"
        for try in 1 2 3 4 5 6 7 8; do
            running || break
            sleep 1
        done
        if running; then echo 'PrintHub is still shutting down' >&2; exit 1; fi
    fi
    rm -f "$pidfile"
    ;;
status)
    if running; then echo "PrintHub running (PID $pid)"; else echo 'PrintHub stopped'; exit 1; fi
    ;;
rollback)
    previous=$(readlink "$base/previous")
    case "$previous" in releases/*) ;; *) echo 'Invalid or missing previous release' >&2; exit 1 ;; esac
    [ -x "$base/$previous/printhub" ]
    current=$(readlink "$base/current")
    "$0" stop
    ln -sfn "$previous" "$base/current"
    if ! "$0" start; then
        ln -sfn "$current" "$base/current"
        "$0" start
        exit 1
    fi
    ln -sfn "$current" "$base/previous"
    ;;
uninstall)
    [ "${2:-}" = "--purge" ] || { echo 'Use uninstall --purge to remove PrintHub and its history'; exit 2; }
    "$0" stop
    [ -d "$base" ] && [ ! -L "$base" ]
    rm -rf "$base" /tmp/printhub-nokia-spool
    rm -f "$logfile"
    ;;
*) echo 'Usage: nokia-control.sh start|stop|status|rollback|uninstall --purge' >&2; exit 2 ;;
esac
