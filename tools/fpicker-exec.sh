#!/bin/sh
# Start fpicker from a cwm binding and pass the chosen paths to a command.
#
# usage: fpicker-exec.sh command [args...]
#
# cwm splits a bind-key command on whitespace and does not process quotes, so
# do not write --exec '...' directly in ~/.cwmrc. Use this wrapper instead:
#
#   bind-key 4-p "/home/you/dev/obdesk/tools/fpicker-exec.sh mpv"
#
# The command has no %f/%F placeholder, so fpicker appends every chosen path,
# already shell-quoted.
set -eu

if [ "$#" -eq 0 ]; then
	echo "usage: fpicker-exec.sh command [args...]" >&2
	exit 2
fi

self_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd) || exit 1

picker=
for candidate in "$self_dir/fpicker" "$self_dir/../fpicker"; do
	if [ -x "$candidate" ]; then
		picker=$candidate
		break
	fi
done

if [ -z "$picker" ]; then
	echo "fpicker-exec.sh: build fpicker first: make fpicker" >&2
	exit 1
fi

exec "$picker" --exec "$*"
