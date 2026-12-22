#!/bin/sh
# Collect xrandr diagnostics for the display helper.
#
# Run this on the OpenBSD machine with the X session up, once for each
# hardware arrangement you care about:
#
#   sh tools/probe-display.sh docked
#   sh tools/probe-display.sh undocked
#
# Each run appends to ~/obdesk-display-probe.txt. The file stays outside git
# and is readable from the Linux side at
# ~/obdesk-display-probe.txt (on the OpenBSD machine).

out="$HOME/obdesk-display-probe.txt"
label=${1:-manual}
repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

{
	echo "== obdesk display probe =="
	date
	printf 'label: %s\n' "$label"
	uname -a
	printf 'DISPLAY=%s\n' "${DISPLAY:-<unset>}"
	if command -v xrandr >/dev/null 2>&1; then
		printf 'xrandr: %s\n' "$(command -v xrandr)"
	else
		echo "xrandr: not installed"
	fi
	echo

	if ! command -v xrandr >/dev/null 2>&1; then
		echo "xrandr is not installed; nothing to collect"
		echo
	elif [ -z "$DISPLAY" ]; then
		echo "DISPLAY is unset; run this from a terminal inside the X session"
		echo
	else
		echo "== xrandr --version =="
		xrandr --version 2>&1 || echo "xrandr --version failed"
		echo
		echo "== xrandr --query =="
		xrandr --query 2>&1 || echo "xrandr --query failed"
		echo
		echo "== xrandr --listmonitors =="
		xrandr --listmonitors 2>&1 || echo "xrandr --listmonitors failed"
		echo
		echo "== obdesk display state =="
		if [ -x "$repo/obctl" ]; then
			"$repo/obctl" display-state 2>&1 | sed -n '1,160p' || true
		else
			echo "obctl not built at $repo/obctl"
		fi
		echo
	fi
} >>"$out" 2>&1

echo "wrote $out"
