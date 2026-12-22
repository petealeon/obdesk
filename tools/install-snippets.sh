#!/bin/sh
# Install or update the obdesk managed config blocks in ~/.cwmrc, ~/.xsession,
# and ~/.Xresources with the checkout path filled in.
#
# Only the block between the ">>> obdesk" and "<<< obdesk" markers is managed.
# Everything else in the files is left alone. Existing files are backed up
# under ~/.obdesk/backups before they are changed.
#
#   sh tools/install-snippets.sh              install/update managed blocks
#   sh tools/install-snippets.sh --dry-run    show the diff without writing
#   sh tools/install-snippets.sh --replace    comment out conflicting bindings
#   sh tools/install-snippets.sh --uninstall  remove managed blocks
#   sh tools/install-snippets.sh --check      verify blocks/conflicts
set -eu

repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cwmrc_template="$repo/etc/cwmrc.snippet"
xsession_template="$repo/etc/xsession.snippet"
xresources_template="$repo/etc/Xresources"

CWMRC="${CWMRC:-$HOME/.cwmrc}"
XSESSION="${XSESSION:-$HOME/.xsession}"
XRESOURCES="${XRESOURCES:-$HOME/.Xresources}"
BACKUP_DIR="${OBDESK_BACKUP_DIR:-$HOME/.obdesk/backups}"

BEGIN_MARK='# >>> obdesk (managed by tools/install-snippets.sh) >>>'
END_MARK='# <<< obdesk <<<'
XR_BEGIN_MARK='! >>> obdesk (managed by tools/install-snippets.sh) >>>'
XR_END_MARK='! <<< obdesk <<<'

mode=install
replace=0
dry_run=0

usage() {
	cat <<'EOF'
usage: sh tools/install-snippets.sh [--dry-run] [--replace] [--uninstall] [--check]

  (no options)  install or update managed obdesk blocks in ~/.cwmrc, ~/.xsession,
                and ~/.Xresources
  --dry-run     print what would change without writing
  --replace     comment out conflicting bind-key lines in ~/.cwmrc
                (prefixed with "# obdesk-replaced:"; --uninstall restores them)
  --uninstall   remove the managed blocks and restore replaced bindings
  --check       verify the blocks match this checkout and report conflicts

Environment:
  CWMRC        target cwmrc (default: ~/.cwmrc)
  XSESSION     target xsession (default: ~/.xsession)
  XRESOURCES   target Xresources (default: ~/.Xresources)
  OBDESK_BACKUP_DIR  backup directory (default: ~/.obdesk/backups)
EOF
}

while [ $# -gt 0 ]; do
	case "$1" in
	-n|--dry-run) dry_run=1 ;;
	--check) mode=check ;;
	--uninstall) mode=uninstall ;;
	--replace) replace=1 ;;
	-h|--help) usage; exit 0 ;;
	*)
		printf 'install-snippets: unknown argument: %s\n' "$1" >&2
		usage >&2
		exit 2
		;;
	esac
	shift
done

for f in "$cwmrc_template" "$xsession_template" "$xresources_template"; do
	if [ ! -r "$f" ]; then
		printf 'install-snippets: missing snippet: %s\n' "$f" >&2
		exit 1
	fi
done

tmp=$(mktemp -d "${TMPDIR:-/tmp}/obdesk-snippets.XXXXXX")
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

strip_block() {
	awk -v b="$BEGIN_MARK" -v e="$END_MARK" '
		$0 == b {
			if (n > 0 && lines[n] == "") n--
			skip = 1
			next
		}
		$0 == e {
			skip = 0
			skip_blank = 1
			next
		}
		skip { next }
		{
			if (skip_blank) {
				skip_blank = 0
				if ($0 == "") next
			}
			lines[++n] = $0
		}
		END { for (i = 1; i <= n; i++) print lines[i] }
	' "$1"
}

restore_replaced() {
	awk '
		/^# obdesk-replaced: / { sub(/^# obdesk-replaced: /, ""); print; next }
		/^! obdesk-replaced: / { sub(/^! obdesk-replaced: /, ""); print; next }
		{ print }
	' "$1"
}

render() {
	esc=$(printf '%s' "$repo" | sed 's/[\\&|]/\\&/g')
	sed "s|@OBDESK@|$esc|g" "$1"
}

make_block() {
	printf '%s\n' "$BEGIN_MARK"
	render "$1"
	printf '%s\n' "$END_MARK"
}

make_keys() {
	awk '/^[[:space:]]*bind-key[[:space:]]/ { print $2 }' "$1" |
		LC_ALL=C sort -u
}

find_conflicts() { # stripped keys
	awk -v kf="$2" '
		BEGIN { while ((getline k < kf) > 0) key[k] = 1 }
		/^[[:space:]]*bind-key[[:space:]]+/ {
			rest = $0
			sub(/^[[:space:]]*bind-key[[:space:]]+/, "", rest)
			split(rest, a, /[[:space:]]+/)
			if (a[1] in key) print $0
		}
	' "$1"
}

comment_conflicts() { # stripped keys
	awk -v kf="$2" '
		BEGIN { while ((getline k < kf) > 0) key[k] = 1 }
		/^[[:space:]]*bind-key[[:space:]]+/ {
			rest = $0
			sub(/^[[:space:]]*bind-key[[:space:]]+/, "", rest)
			split(rest, a, /[[:space:]]+/)
			if (a[1] in key) {
				print "# obdesk-replaced: " $0
				next
			}
		}
		{ print }
	' "$1"
}

find_xsession_warnings() { # stripped
	awk '
		/^[[:space:]]*#/ { next }
		/cycle-wallpaper/ {
			print "other cycle-wallpaper line: " $0
			next
		}
		/obdeskd/ {
			print "other obdeskd start: " $0
			next
		}
		/audio-select|switch-audio|audio-output/ {
			print "old audio helper: " $0
			next
		}
		/AUDIODEVICE=.*snd\/[0-9]/ {
			print "pinned AUDIODEVICE: " $0
		}
	' "$1"
}

strip_xresource_block() {
	awk -v b="$XR_BEGIN_MARK" -v e="$XR_END_MARK" -v b2="$BEGIN_MARK" -v e2="$END_MARK" '
		$0 == b || $0 == b2 { skip = 1; next }
		($0 == e || $0 == e2) { skip = 0; skip_blank = 1; next }
		skip { next }
		{
			if (skip_blank) { skip_blank = 0; if ($0 == "") next }
			print
		}
	' "$1"
}

make_xresources_block() {
	printf '%s\n' "$XR_BEGIN_MARK"
	cat "$1"
	printf '%s\n' "$XR_END_MARK"
}

find_xresources_warnings() { # stripped
	awk '
		/^[[:space:]]*!/ { next }
		/^[[:space:]]*$/ { next }
		/^[[:space:]]*xmenu\./ {
			print "other xmenu resource: " $0
			next
		}
	' "$1"
}

extract_block() {
	awk -v b="$BEGIN_MARK" -v e="$END_MARK" '
		$0 == b { on = 1 }
		on { print }
		$0 == e && on { on = 0 }
	' "$1"
}

extract_xresource_block() {
	awk -v b="$XR_BEGIN_MARK" -v e="$XR_END_MARK" -v b2="$BEGIN_MARK" -v e2="$END_MARK" '
		$0 == b || $0 == b2 { on = 1 }
		on { print }
		($0 == e || $0 == e2) && on { on = 0 }
	' "$1"
}

backup_file() {
	[ -f "$1" ] || return 0
	mkdir -p "$BACKUP_DIR"
	base=$(basename "$1")
	base=${base#.}
	ts=$(date +%Y%m%d-%H%M%S)
	dest="$BACKUP_DIR/$base.$ts"
	n=2
	while [ -e "$dest" ]; do
		dest="$BACKUP_DIR/$base.$ts.$n"
		n=$((n + 1))
	done
	cp -p "$1" "$dest"
	printf 'backup: %s\n' "$dest" >&2
}

commit() { # target newfile
	target=$1
	new=$2
	if [ ! -e "$target" ]; then
		if [ "$dry_run" = 1 ]; then
			printf '%s: would create\n' "$target"
			printf '%s\n' '--- /dev/null' "+++ $target"
			sed 's/^/+/' "$new"
		else
			cat "$new" >"$target"
			printf '%s: created\n' "$target"
		fi
		return 0
	fi
	if cmp -s "$target" "$new"; then
		printf '%s: unchanged\n' "$target"
		return 0
	fi
	if [ "$dry_run" = 1 ]; then
		printf '%s: would update\n' "$target"
		diff -u "$target" "$new" || true
		return 0
	fi
	backup_file "$target"
	cat "$new" >"$target"
	printf '%s: updated\n' "$target"
}

append_block() { # stripped block
	awk -v bf="$2" '
		{ lines[NR] = $0 }
		END {
			for (i = 1; i <= NR; i++) print lines[i]
			if (NR > 0) print ""
			while ((getline line < bf) > 0) print line
			close(bf)
		}
	' "$1"
}

install_cwmrc() {
	if [ -f "$CWMRC" ]; then
		restore_replaced "$CWMRC" >"$tmp/cwm.base"
	else
		: >"$tmp/cwm.base"
	fi
	strip_block "$tmp/cwm.base" >"$tmp/cwm.stripped"
	make_block "$cwmrc_template" >"$tmp/cwm.block"
	make_keys "$tmp/cwm.block" >"$tmp/cwm.keys"

	conflicts=$(find_conflicts "$tmp/cwm.stripped" "$tmp/cwm.keys")
	if [ -n "$conflicts" ]; then
		if [ "$replace" = 1 ]; then
			printf '%s: commenting out conflicting bindings (restored by --uninstall):\n' "$CWMRC" >&2
			printf '%s\n' "$conflicts" | sed 's/^/  /' >&2
			comment_conflicts "$tmp/cwm.stripped" "$tmp/cwm.keys" >"$tmp/cwm.newbase"
		else
			printf '%s: warning: conflicting bindings outside the obdesk block:\n' "$CWMRC" >&2
			printf '%s\n' "$conflicts" | sed 's/^/  /' >&2
			printf '  obdesk may not win those keys. Re-run with --replace to comment them out.\n' >&2
			cp "$tmp/cwm.stripped" "$tmp/cwm.newbase"
		fi
	else
		cp "$tmp/cwm.stripped" "$tmp/cwm.newbase"
	fi

	refs=$(grep -v '^[[:space:]]*#' "$tmp/cwm.newbase" |
		grep -E 'obdesk-key\.sh|/obwall' || true)
	if [ -n "$refs" ]; then
		printf '%s: warning: existing obdesk references outside the managed block:\n' "$CWMRC" >&2
		printf '%s\n' "$refs" | sed 's/^/  /' >&2
	fi

	append_block "$tmp/cwm.newbase" "$tmp/cwm.block" >"$tmp/cwm.new"
	commit "$CWMRC" "$tmp/cwm.new"
}

install_xsession() {
	if [ -f "$XSESSION" ]; then
		restore_replaced "$XSESSION" >"$tmp/x.base"
	else
		: >"$tmp/x.base"
	fi
	strip_block "$tmp/x.base" >"$tmp/x.stripped"
	make_block "$xsession_template" >"$tmp/x.block"

	warns=$(find_xsession_warnings "$tmp/x.stripped")
	if [ -n "$warns" ]; then
		printf '%s: warning: other session setup found outside the managed block:\n' "$XSESSION" >&2
		printf '%s\n' "$warns" | sed 's/^/  /' >&2
	fi

	if grep -qE '^[[:space:]]*exec[[:space:]].*cwm' "$tmp/x.stripped"; then
		awk -v bf="$tmp/x.block" '
			!done && /^[[:space:]]*exec[[:space:]].*cwm/ {
				print ""
				while ((getline line < bf) > 0) print line
				close(bf)
				print ""
				done = 1
			}
			{ print }
			END { if (!done) exit 3 }
		' "$tmp/x.stripped" >"$tmp/x.new" || {
			printf '%s: could not insert before exec cwm\n' "$XSESSION" >&2
			exit 1
		}
	else
		printf '%s: warning: no "exec cwm" line found; appending obdesk block at end\n' "$XSESSION" >&2
		append_block "$tmp/x.stripped" "$tmp/x.block" >"$tmp/x.new"
	fi
	commit "$XSESSION" "$tmp/x.new"
}

install_xresources() {
	if [ -f "$XRESOURCES" ]; then
		restore_replaced "$XRESOURCES" >"$tmp/xr.base"
	else
		: >"$tmp/xr.base"
	fi
	strip_xresource_block "$tmp/xr.base" >"$tmp/xr.stripped"
	make_xresources_block "$xresources_template" >"$tmp/xr.block"

	warns=$(find_xresources_warnings "$tmp/xr.stripped")
	if [ -n "$warns" ]; then
		if [ "$replace" = 1 ]; then
			printf '%s: commenting out conflicting xmenu resources (restored by --uninstall):\n' "$XRESOURCES" >&2
			printf '%s\n' "$warns" | sed 's/^/  /' >&2
			awk '
				/^[[:space:]]*!/ { print; next }
				/^[[:space:]]*xmenu\./ { print "! obdesk-replaced: " $0; next }
				{ print }
			' "$tmp/xr.stripped" >"$tmp/xr.newbase"
		else
			printf '%s: warning: other xmenu resources outside the managed block:\n' "$XRESOURCES" >&2
			printf '%s\n' "$warns" | sed 's/^/  /' >&2
			printf '  remove/comment them or re-run with --replace so the obdesk theme wins.\n' >&2
			cp "$tmp/xr.stripped" "$tmp/xr.newbase"
		fi
	else
		cp "$tmp/xr.stripped" "$tmp/xr.newbase"
	fi

	# Keep existing non-obdesk Xresources (DPI, cursor, etc.) and append the
	# managed obdesk theme block at the end.
	awk 'NF{seen=1} seen{print}' "$tmp/xr.newbase" >"$tmp/xr.stripped2"
	if [ -s "$tmp/xr.stripped2" ]; then
		cat "$tmp/xr.stripped2" >"$tmp/xr.new"
		printf '\n' >>"$tmp/xr.new"
		cat "$tmp/xr.block" >>"$tmp/xr.new"
	else
		cat "$tmp/xr.block" >"$tmp/xr.new"
	fi
	printf '\n' >>"$tmp/xr.new"
	commit "$XRESOURCES" "$tmp/xr.new"
}

uninstall_one() {
	if [ ! -f "$1" ]; then
		printf '%s: not found\n' "$1"
		return 0
	fi
	restore_replaced "$1" >"$tmp/u.base"
	strip_block "$tmp/u.base" >"$tmp/u.new"
	commit "$1" "$tmp/u.new"
}

check() {
	status=0
	make_block "$cwmrc_template" >"$tmp/cwm.block"
	make_keys "$tmp/cwm.block" >"$tmp/cwm.keys"
	if [ ! -f "$CWMRC" ]; then
		printf '%s: missing\n' "$CWMRC"
		status=1
	else
		extract_block "$CWMRC" >"$tmp/cwm.current"
		if [ ! -s "$tmp/cwm.current" ]; then
			printf '%s: obdesk block missing\n' "$CWMRC"
			status=1
		elif cmp -s "$tmp/cwm.current" "$tmp/cwm.block"; then
			printf '%s: obdesk block up to date\n' "$CWMRC"
		else
			printf '%s: obdesk block is stale (re-run install-snippets.sh)\n' "$CWMRC"
			status=1
		fi
		strip_block "$CWMRC" >"$tmp/cwm.stripped"
		conflicts=$(find_conflicts "$tmp/cwm.stripped" "$tmp/cwm.keys")
		if [ -n "$conflicts" ]; then
			printf '%s: conflicts outside the obdesk block:\n' "$CWMRC"
			printf '%s\n' "$conflicts" | sed 's/^/  /'
			status=1
		fi
	fi

	make_block "$xsession_template" >"$tmp/x.block"
	if [ ! -f "$XSESSION" ]; then
		printf '%s: missing\n' "$XSESSION"
		status=1
	else
		extract_block "$XSESSION" >"$tmp/x.current"
		if [ ! -s "$tmp/x.current" ]; then
			printf '%s: obdesk block missing\n' "$XSESSION"
			status=1
		elif cmp -s "$tmp/x.current" "$tmp/x.block"; then
			printf '%s: obdesk block up to date\n' "$XSESSION"
		else
			printf '%s: obdesk block is stale (re-run install-snippets.sh)\n' "$XSESSION"
			status=1
		fi
		exec_line=$(grep -nE '^[[:space:]]*exec[[:space:]].*cwm' "$XSESSION" |
			head -n 1 | cut -d: -f1 || true)
		block_line=$(grep -nF "$BEGIN_MARK" "$XSESSION" |
			head -n 1 | cut -d: -f1 || true)
		if [ -n "$exec_line" ] && [ -n "$block_line" ] &&
			[ "$block_line" -gt "$exec_line" ]; then
			printf '%s: obdesk block is after exec cwm\n' "$XSESSION"
			status=1
		fi
		strip_block "$XSESSION" >"$tmp/x.stripped"
		warns=$(find_xsession_warnings "$tmp/x.stripped")
		if [ -n "$warns" ]; then
			printf '%s: warnings:\n' "$XSESSION"
			printf '%s\n' "$warns" | sed 's/^/  /'
		fi
	fi

	make_xresources_block "$xresources_template" >"$tmp/xr.block"
	if [ ! -f "$XRESOURCES" ]; then
		printf '%s: missing\n' "$XRESOURCES"
		status=1
	else
		extract_xresource_block "$XRESOURCES" >"$tmp/xr.current"
		if [ ! -s "$tmp/xr.current" ]; then
			printf '%s: obdesk block missing\n' "$XRESOURCES"
			status=1
		elif cmp -s "$tmp/xr.current" "$tmp/xr.block"; then
			printf '%s: obdesk block up to date\n' "$XRESOURCES"
		else
			printf '%s: obdesk block is stale (re-run install-snippets.sh)\n' "$XRESOURCES"
			status=1
		fi
		strip_xresource_block "$XRESOURCES" >"$tmp/xr.stripped"
		warns=$(find_xresources_warnings "$tmp/xr.stripped")
		if [ -n "$warns" ]; then
			printf '%s: warnings:\n' "$XRESOURCES"
			printf '%s\n' "$warns" | sed 's/^/  /'
			status=1
		fi
	fi
	return "$status"
}

case "$mode" in
install)
	install_cwmrc
	install_xsession
	install_xresources
	;;
uninstall)
	uninstall_one "$CWMRC"
	uninstall_one "$XSESSION"
	uninstall_one "$XRESOURCES"
	;;
check)
	if check; then
		exit 0
	else
		exit 1
	fi
	;;
esac
