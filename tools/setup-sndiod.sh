#!/bin/sh
# One-time setup: expose all local audio devices to sndiod so obdesk can
# switch outputs with sndioctl server.device=N, without restarting sndiod.
set -eu

flags=""
for n in 0 1 2 3; do
	flags="$flags -f rsnd/$n"
done

printf 'setting sndiod flags:%s\n' "$flags"
doas /usr/sbin/rcctl set sndiod flags "$flags"
doas /usr/sbin/rcctl restart sndiod
printf 'sndiod now exposes these devices; obdesk can switch between them.\n'
