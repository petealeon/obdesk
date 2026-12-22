#!/bin/sh
# Read-only obdesk setup diagnostic. Run from the checkout on the target
# OpenBSD machine. It reports drift/conflicts; it does not change files.
set -eu

repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
PATH=$PATH:/usr/X11R6/bin:/usr/local/bin
export PATH

fail=0
warn=0

ok()   { printf 'ok: %s\n' "$*"; }
note() { printf 'note: %s\n' "$*"; }
bad()  { printf 'problem: %s\n' "$*"; fail=1; }
warnf(){ printf 'warning: %s\n' "$*"; warn=1; }

have() { command -v "$1" >/dev/null 2>&1; }

printf '== obdesk doctor ==\n'
printf 'checkout: %s\n' "$repo"
uname -a 2>/dev/null || true
printf 'DISPLAY=%s\n' "${DISPLAY:-<unset>}"
echo

printf '== managed config ==\n'
if [ -x "$repo/tools/install-snippets.sh" ]; then
	if sh "$repo/tools/install-snippets.sh" --check; then
		ok "managed cwm/xsession/Xresources blocks match this checkout"
	else
		bad "managed config is missing/stale/conflicting (see lines above)"
	fi
else
	bad "missing tools/install-snippets.sh"
fi
echo

printf '== binaries ==\n'
for f in obdeskd obctl obhud obhold obwaitwin obmenu obwall; do
	if [ -x "$repo/$f" ]; then
		ok "built: $repo/$f"
	else
		bad "missing built binary: $repo/$f (run make)"
	fi
done
if [ -x "$repo/fpicker" ]; then
	ok "built: $repo/fpicker"
else
	note "fpicker not built (optional; run make fpicker if you use it)"
fi
for cmd in obdeskd obctl obwall cycle-wallpaper; do
	p=$(command -v "$cmd" 2>/dev/null || true)
	if [ -n "$p" ]; then
		case "$p" in
		"$repo"/*|"$HOME/.local/bin/$cmd") ok "$cmd resolves to $p" ;;
		*) warnf "$cmd resolves to $p (may shadow the checkout/install you expect)" ;;
		esac
	else
		note "$cmd not on PATH (running from checkout is fine)"
	fi
done
echo

printf '== cwm/xsession drift ==\n'
for f in "$HOME/.cwmrc" "$HOME/.xsession" "$HOME/.Xresources"; do
	if [ -r "$f" ]; then ok "present: $f"; else warnf "missing: $f"; fi
done
if [ -r "$HOME/.cwmrc" ]; then
	# bindings that commonly fight obdesk
	tmpcwm=$(mktemp "${TMPDIR:-/tmp}/obdesk-doctor.XXXXXX")
	awk '
		/^[[:space:]]*#/ { next }
		/bind-key[[:space:]]/ && /(XF86Audio|volume|audio-select|switch-audio|display[^-]|obwall|cycle-wallpaper)/ {
			print "  " $0
		}
	' "$HOME/.cwmrc" >"$tmpcwm" 2>/dev/null || true
	if [ -s "$tmpcwm" ]; then
		warnf "possible conflicting/duplicate bindings in ~/.cwmrc:"
		cat "$tmpcwm"
	else
		ok "no obvious conflicting audio/display/wallpaper bindings outside comments"
	fi
	rm -f "$tmpcwm"
fi
if [ -r "$HOME/.xsession" ]; then
	tmpx=$(mktemp "${TMPDIR:-/tmp}/obdesk-doctor.XXXXXX")
	awk '
		/^[[:space:]]*#/ { next }
		/cycle-wallpaper/ && !/cycle-wallpaper[[:space:]]+restore/ && !/obdesk/ {
			print "  bare/old cycle-wallpaper line: " $0
		}
		/(audio-select|switch-audio|audio-output|AUDIODEVICE=.*snd\/)/ {
			print "  old audio setup: " $0
		}
	' "$HOME/.xsession" >"$tmpx" 2>/dev/null || true
	if [ -s "$tmpx" ]; then
		warnf "possible xsession drift:"
		cat "$tmpx"
	else
		ok "no obvious old audio/cycle-wallpaper lines in ~/.xsession"
	fi
	rm -f "$tmpx"
fi
echo

printf '== X resources ==\n'
if have xrdb; then
	xrdb -query 2>/dev/null | grep '^xmenu\.' || warnf "no xmenu.* resources loaded (run xrdb -merge ~/.Xresources or start a new session)"
else
	note "xrdb not on PATH"
fi
echo

printf '== obdesk runtime ==\n'
if [ -x "$repo/obctl" ]; then
	if "$repo/obctl" ping >/dev/null 2>&1; then
		ok "obctl ping"
		"$repo/obctl" state 2>/dev/null | sed -n '1,40p' || true
	else
		warnf "obctl ping failed (daemon not running?)"
	fi
else
	note "obctl not built"
fi
ps -axo pid=,ppid=,comm= 2>/dev/null | grep -E '(obdeskd|obhud|obhold|obwaitwin)$' || note "no obdesk processes running"
if [ -S "$HOME/.obdesk/obdesk.sock" ]; then ok "socket exists: ~/.obdesk/obdesk.sock"; else note "no ~/.obdesk/obdesk.sock"; fi
if [ -r "$HOME/.obdesk/display.json" ]; then
	note "display prefs: $(tr '\n' ' ' < "$HOME/.obdesk/display.json" | sed 's/  */ /g')"
fi
echo

printf '== audio ==\n'
if have rcctl; then
	rcctl get sndiod flags 2>/dev/null || note "could not read sndiod flags"
fi
if have sndioctl; then
	sndioctl -n server.device 2>/dev/null | sed 's/^/server.device=/' || true
	sndioctl 2>/dev/null | grep -E '^(server\.device|output\.level|output\.mute)=' | head -10 || true
else
	note "sndioctl not on PATH"
fi
echo

printf '== display ==\n'
if have xrandr && [ -n "${DISPLAY:-}" ]; then
	xrandr --query 2>/dev/null | grep ' connected' || true
else
	note "xrandr/DISPLAY unavailable (run inside X session for display checks)"
fi
echo

if [ "$fail" -ne 0 ]; then
	printf 'doctor: PROBLEMS FOUND\n'
	exit 1
fi
if [ "$warn" -ne 0 ]; then
	printf 'doctor: warnings (review above)\n'
	exit 0
fi
printf 'doctor: ok\n'
