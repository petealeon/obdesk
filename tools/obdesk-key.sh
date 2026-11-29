#!/bin/sh
# Run an obctl command from a cwm binding and keep failures visible.
log="$HOME/.obdesk/key.log"
mkdir -p "$HOME/.obdesk" || exit 1

here=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd) || exit 1
obctl="$here/obctl"

if [ ! -x "$obctl" ]; then
	{
		printf '\n== %s ==\n' "$(date)"
		printf 'command: obctl %s\n' "$*"
		echo "obctl not found or not executable: $obctl"
	} >>"$log" 2>&1
	exit 1
fi

{
	printf '\n== %s ==\n' "$(date)"
	printf 'command: obctl %s\n' "$*"
	"$obctl" "$@" 2>&1
	status=$?
	printf 'exit: %d\n' "$status"
} >>"$log" 2>&1
