#!/bin/sh
# Restart obdeskd from this checkout and verify IPC.
set -e

repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$HOME/.obdesk"

# Apply the single shared theme immediately. ~/.xsession should also do this
# at login; this call repairs sessions where an old block still merges the
# deleted etc/Xresources.snippet.
if [ -n "${DISPLAY:-}" ] && command -v xrdb >/dev/null 2>&1 &&
	[ -r "$HOME/.Xresources" ]; then
	xrdb -merge "$HOME/.Xresources" || true
fi

pkill -x obdeskd 2>/dev/null || true
sleep 1
rm -f "$HOME/.obdesk/obdesk.sock"

cd "$repo"
./obdeskd >>"$HOME/.obdesk/obdeskd.log" 2>&1 &
sleep 1
"$repo/obctl" ping
