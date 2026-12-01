#!/bin/sh
# Rebuild this checkout, restart obdeskd, and verify IPC.
set -e

repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$HOME/.obdesk"

cd "$repo"
make

# Apply the single shared theme immediately. ~/.xsession should also do this
# at login; this call repairs sessions where an old block still merges the
# deleted etc/Xresources.snippet.
if [ -n "${DISPLAY:-}" ] && command -v xrdb >/dev/null 2>&1 &&
	[ -r "$HOME/.Xresources" ]; then
	xrdb -merge "$HOME/.Xresources" || true
fi

# The daemon normally shuts its helpers down on SIGTERM, but a previous
# crash or a stale binary can leave one behind.
pkill -x obdeskd 2>/dev/null || true
pkill -x obhud 2>/dev/null || true
pkill -x obhold 2>/dev/null || true
pkill -x obwaitwin 2>/dev/null || true
sleep 1
rm -f "$HOME/.obdesk/obdesk.sock"

./obdeskd >>"$HOME/.obdesk/obdeskd.log" 2>&1 &
sleep 1
"$repo/obctl" ping
