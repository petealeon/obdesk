#!/bin/sh
# Collect sanitized audio diagnostics. Output stays outside git.
out="$HOME/obdesk-probe.txt"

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
	grep -iE 'bind-key.*(audio|volume|sound)' "$HOME/.cwmrc" 2>/dev/null || echo "none"
} > "$out" 2>&1

echo "wrote $out"
cat "$out"
