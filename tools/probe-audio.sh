#!/bin/sh
# Collect sanitized audio diagnostics. Output stays outside git.
out="$HOME/obdesk-probe.txt"
repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

{
	echo "== obdesk audio probe =="
	date
	uname -a
	echo
	echo "== packages =="
	pkg_info 2>/dev/null | grep -E '^(go|xmenu|imlib2)-' || echo "pkg_info unavailable"
	echo
	echo "== xmenu =="
	if command -v xmenu >/dev/null 2>&1; then
		echo "xmenu: $(command -v xmenu)"
	else
		echo "xmenu not installed"
	fi
	echo "DISPLAY=$DISPLAY"
	echo
	echo "== Xresources =="
	xrdb -query 2>/dev/null | grep -E '^xmenu\.' || echo "xmenu resources not loaded"
	echo "-- ~/.xsession obdesk/theme lines"
	grep -nE 'xrdb|Xresources|OBDESK_DIR|obdeskd' "$HOME/.xsession" 2>/dev/null || true
	echo
	echo "== obdesk ipc =="
	if [ -x "$repo/obctl" ]; then
		"$repo/obctl" ping 2>&1 || echo "obctl ping failed"
		"$repo/obctl" state 2>&1 | sed -n '1,80p' || true
	else
		echo "obctl not built at $repo/obctl"
	fi
	echo
	echo "== obdesk socket =="
	ls -la "$HOME/.obdesk" 2>&1 || echo "no $HOME/.obdesk"
	echo
	echo "== obdesk logs =="
	echo "-- obdeskd.log"
	tail -n 80 "$HOME/.obdesk/obdeskd.log" 2>&1 || true
	echo "-- key.log"
	tail -n 80 "$HOME/.obdesk/key.log" 2>&1 || true
	echo
	echo "== audio hardware =="
	dmesg 2>/dev/null | grep -iE 'audio|uaudio|azalia|hda|codec' || echo "no audio lines in dmesg"
	echo
	ls -l /dev/audio* 2>/dev/null || echo "no /dev/audio*"
	echo
	if command -v audioctl >/dev/null 2>&1; then
		audioctl -a 2>&1 || true
	else
		echo "audioctl unavailable"
	fi
	echo
	echo "== sndioctl values =="
	sndioctl 2>&1 || echo "sndioctl failed"
	echo
	echo "== sndioctl -d =="
	sndioctl -d 2>&1 || echo "sndioctl -d failed"
	echo
	echo "== sndioctl -i =="
	sndioctl -i 2>&1 || echo "sndioctl -i failed"
	echo
	echo "== sndiod config =="
	rcctl get sndiod flags 2>&1 || true
	echo
	echo "== recording sysctl =="
	sysctl kern.audio.record 2>&1 || true
	echo
	echo "== existing cwm audio bindings =="
	grep -iE 'bind-key.*(obdesk|audio|volume|sound)' "$HOME/.cwmrc" 2>/dev/null || echo "none"
} > "$out" 2>&1

echo "wrote $out"
cat "$out"
