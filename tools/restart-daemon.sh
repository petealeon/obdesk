#!/bin/sh
# Restart obdeskd from this checkout and verify IPC.
set -e

repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$HOME/.obdesk"

pkill -x obdeskd 2>/dev/null || true
sleep 1
rm -f "$HOME/.obdesk/obdesk.sock"

cd "$repo"
if [ -r "$repo/etc/Xresources.snippet" ] && command -v xrdb >/dev/null 2>&1; then
	xrdb -merge "$repo/etc/Xresources.snippet"
fi
./obdeskd >>"$HOME/.obdesk/obdeskd.log" 2>&1 &
sleep 1
"$repo/obctl" ping
