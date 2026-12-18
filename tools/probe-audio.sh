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
	pkg_info 2>/dev/null | grep -E '^(go|imlib2)-' || echo "pkg_info unavailable"
	echo
	echo "== overlay menu =="
	if [ -x "$repo/obmenu" ]; then
		echo "obmenu: $repo/obmenu"
	else
		echo "obmenu not built at $repo/obmenu (run make)"
	fi
	if command -v xmenu >/dev/null 2>&1; then
		echo "xmenu fallback: $(command -v xmenu)"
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
		"$repo/obctl" state 2>&1 | sed -n '1,120p' || true
		"$repo/obctl" notices 2>&1 || true
	else
		echo "obctl not built at $repo/obctl"
	fi
	echo
	echo "== obdesk processes =="
	ps -axo pid=,ppid=,comm= | grep -E '(obdeskd|obhud|obhold|obwaitwin)$' ||
		echo "no obdesk processes"
	echo "-- helpers"
	ls -l "$repo/obhud" "$repo/obhold" "$repo/obwaitwin" "$repo/obmenu" 2>&1 || true
	echo
	echo "== launch watch list =="
	if [ -r "$HOME/.obdesk/apps" ]; then
		echo "-- ~/.obdesk/apps"
		sed -n '1,80p' "$HOME/.obdesk/apps" 2>&1
	else
		echo "no ~/.obdesk/apps; using built-in defaults"
	fi
	echo "-- watched applications currently running"
	ps -axo comm= | sort -u |
		grep -iE 'firefox|thunderbird|chrome|chromium|soffice|gimp|inkscape|mpv|vlc|signal|krita|obs' ||
		echo "none"
	echo
	echo "== sndiod live controls =="
	sndioctl -f snd/default 2>&1 |
		grep -E '^(server\.device|output\.|app/)' ||
		echo "no selected controls"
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
	echo "== sndioctl per configured device =="
	for n in 0 1 2 3; do
		echo "-- snd/$n"
		sndioctl -f "snd/$n" -d 2>&1 |
			grep -E 'server\.device|output\.level' ||
			echo "unavailable"
	done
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
