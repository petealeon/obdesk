# obdesk

Small keyboard-driven audio overlay for OpenBSD 8.0 with cwm.

This is an experimental personal project. It is not production software, has no warranty, and may break your audio setup or your workflow. Use it only on a machine you are willing to fix by hand.

## After pulling on OpenBSD

On this machine the checkout is `~/dev/obdesk`. Pull, rebuild, and restart the daemon like this:

```
cd ~/dev/obdesk
git pull
make clean
make
sh tools/restart-daemon.sh
```

Only run `sh tools/setup-sndiod.sh` once, or when the device list is wrong. Do not run it on every pull.

`restart-daemon.sh` now merges `~/.Xresources` into the live X session. Verify the shared theme with:

```
xrdb -query | grep '^xmenu\.'
```

If that prints nothing, `~/.xsession` is still stale. Replace the old block that mentions `$HOME/dev/obdeskd` or `etc/Xresources.snippet` with:

```
[ ! -r "$HOME/.Xresources" ] || xrdb -merge "$HOME/.Xresources"
mkdir -p "$HOME/.obdesk"
OBDESK_DIR="$HOME/dev/obdesk"
"$OBDESK_DIR/obdeskd" >>"$HOME/.obdesk/obdeskd.log" 2>&1 &
```

Then log out and back in (or restart the X session). cwm bindings are documented separately in `etc/cwmrc.snippet`; `~/.cwmrc` already has the main ones on this machine.

Quick checks after restarting:

- `Super+A` opens the overlay. Type `o2` and press Enter to select the ThinkPad Dock.
- `./obctl state` should show device `2` with `"selected": true` and `"preferred_device": "2"`.
- If the output drifts back, check `grep restored ~/.obdesk/obdeskd.log`.
- For a full diagnostic dump, run `sh tools/probe-audio.sh` and read `~/obdesk-probe.txt`.

## Test on OpenBSD

Go and a C compiler are already in the OpenBSD base/ports setup here. You only need `xmenu`:

```
doas pkg_add xmenu
```

Clone and build:

```
git clone https://github.com/petealeon/obdesk.git
cd obdesk
make
```

For an existing checkout, pull and rebuild with:

```
git pull
make clean
make
sh tools/setup-sndiod.sh   # once, to expose all devices to sndiod
sh tools/restart-daemon.sh
```

Start `obdeskd` once per X session. Replace the old `$HOME/dev/obdeskd` / `etc/Xresources.snippet` block in `~/.xsession` with this before `exec cwm` (see `etc/xsession.snippet`):

```
[ ! -r "$HOME/.Xresources" ] || xrdb -merge "$HOME/.Xresources"
mkdir -p "$HOME/.obdesk"
"/absolute/path/to/obdesk/obdeskd" >>"$HOME/.obdesk/obdeskd.log" 2>&1 &
```

cwm does not expand `$HOME` or run a shell. Bind the wrapper by absolute path:

```
bind-key 4-a   "/absolute/path/to/obdesk/tools/obdesk-key.sh audio"
bind-key 4S-a  "/absolute/path/to/obdesk/tools/obdesk-key.sh hud"
bind-key 4-d   "/absolute/path/to/obdesk/tools/obdesk-key.sh devnext"
bind-key 4S-d  "/absolute/path/to/obdesk/tools/obdesk-key.sh devprev"
```

The wrapper logs failures to `~/.obdesk/key.log`, which makes silent cwm failures diagnosable. `make install` is optional; running from the checkout is fine.

There is one theme source: `~/.Xresources`. Load it from `~/.xsession` as shown above; `sh tools/restart-daemon.sh` also merges it immediately into the live session. If the overlay still uses the default xmenu look, check `xrdb -query | grep '^xmenu\.'` and remove any stale `etc/Xresources.snippet` line from `~/.xsession`. `xmenu` and the obdesk HUD both read the same `xmenu.*` resources, so there is no obdesk-specific theme file and no `OBDESK_FONT` / `OBDESK_FG` / `OBDESK_BG` variables. For this machine's cwm look, the shared block is:

```
xmenu*font: IBMPlexMono:pixelsize=20:antialias=true
xmenu*height: 28
xmenu*borderWidth: 1
xmenu*background: #161616
xmenu*foreground: #f4f4f4
xmenu*selbackground: #b22222
xmenu*selforeground: #f4f4f4
xmenu*separator: #262626
xmenu*border: #b22222
```

cwm itself reads `~/.cwmrc`, so keep the matching hex values there too. The HUD uses `xmenu.font`, `xmenu.foreground`, and `xmenu.background`; the remaining keys style `xmenu`.

Then:

- `Super+A` opens the audio menu.
- `Super+Shift+A` toggles the one-line HUD in the top-right corner.
- `Super+D` / `Super+Shift+D` cycle output devices without opening a menu.
- `Super+0` through `Super+3` switch directly to a device by its sndiod index. Add bindings for more indexes if sndiod exposes more than four.
- `./obctl state` prints current audio state as JSON.
- `./obctl set output.level 0.5` is the scriptable raw sndioctl equivalent.

### Main overlay

The menu follows this order:

- `AUDIO`
- `[m] Master:` with `[m-] -`, `[m+] +`, and quick `[m25] 25%` through `[m100] 100%` levels.
- `Applications` with each app, its level, and per-app `[a?-]` / `[a?+]` adjustments.
- `Output Device` with the current output marked `> [oN] N - Name <` and every device available by code.
- `Input`, with actions only when sndiod exposes them.
- `[dd] Details >`, a pop-out containing the raw `sndioctl` lines.

The bracketed text is a type-ahead code: type it, then press Enter. Codes are unique, so `[o2]` always means device 2 and `[m50]` always means the 50% master level. The line prefixed with `>` in `Master` or `Applications` is the target that the volume keys control. `Master` means sndiod's current output volume, so it follows whichever device is selected. Selecting an app labelled `playing` makes the volume keys adjust that app; when it stops playing, the target falls back to `Master`. Idle controls stay available for one-off `-5%` / `+5%` adjustments, but cannot become the volume-key target. `Mute` still toggles sndiod's master output mute.

sndiod keeps `app/NAME.level` controls after a program exits. obdesk checks which processes currently hold sndio sockets via `fstat`, so only live streams are labelled `playing` and are the only apps shown in the HUD. If `fstat` cannot read the sockets, obdesk reports no active app rather than guessing from process names.

### Keyboard navigation

`xmenu` is fully keyboard driven:

- Up/Down or Tab/Shift-Tab move through items.
- Home/End jump to the first/last item.
- Enter or Right opens a submenu or runs the selected item.
- Left or Escape goes back from a submenu; Escape at the top level closes the menu.
- Type letters to jump to a matching item; Backspace clears the search.
- 1-9 highlight the nth item.

The fastest in-menu method is the bracketed code shown on every actionable row: type `[o2]` as `o2`, then press Enter. This is xmenu's type-to-select, not a chord; it works while the menu owns the keyboard. The old `1-9` keys only highlight the nth row in xmenu 4.6.1 and still need Enter, so prefer the printed codes. xmenu grabs the keyboard while open, so cwm's global digit bindings do not fire inside the menu; they are for switching without opening it:

```
bind-key 4-0 "/absolute/path/to/obdesk/tools/obdesk-key.sh device 0"
bind-key 4-1 "/absolute/path/to/obdesk/tools/obdesk-key.sh device 1"
bind-key 4-2 "/absolute/path/to/obdesk/tools/obdesk-key.sh device 2"
bind-key 4-3 "/absolute/path/to/obdesk/tools/obdesk-key.sh device 3"
```

In cwm, `4-1` means hold Super while pressing `1`; it is not a chord typed in sequence. After editing `~/.cwmrc`, restart cwm or run `cwm -n` to check the file. If a binding still does nothing, check `~/.obdesk/key.log`: it records every wrapper invocation. No entry means cwm never ran the binding (old cwmrc, wrong keysym, or no reload). An entry ending in `obdeskd not running` means the daemon needs `sh tools/restart-daemon.sh` and the correct absolute path in `~/.xsession`. On this machine, replace the stale `OBDESK_DIR="$HOME/dev/obdeskd"` with `OBDESK_DIR="$HOME/dev/obdesk"`.

### Volume keys

The menu volume actions follow the selected target. Your existing `~/bin/volume` script prefers the device saved in `~/.config/audio-device` (`snd/0`), so its keys keep adjusting internal audio. Rebind the keys to obdesk so they follow the current output or selected app:

```
bind-key XF86AudioRaiseVolume "/absolute/path/to/obdesk/tools/obdesk-key.sh volup"
bind-key XF86AudioLowerVolume "/absolute/path/to/obdesk/tools/obdesk-key.sh voldown"
bind-key XF86AudioMute        "/absolute/path/to/obdesk/tools/obdesk-key.sh mute"
```

The equivalent direct commands are `obctl volume up`, `obctl volume down`, and `obctl volume mute`.

### Physical device switching

Run `sh tools/setup-sndiod.sh` once. It sets `sndiod` flags to `-f rsnd/0 -f rsnd/1 -f rsnd/2 -f rsnd/3` and restarts it once. After that the device entries list every device sndiod exposes, using the exact name reported in `server.device=(...)`, and switch with `sndioctl server.device=N`: no `doas` and no `sndiod` restart per switch, so running playback moves to the new output immediately.

If the menu shows only one device, run the setup script. `obdeskd` polls every two seconds, so attached or removed devices appear without restarting the daemon. It also keeps the last device chosen through obdesk as the preferred output: if sndiod migrates back to device 0 after a retain/reopen event, obdeskd re-applies the preferred device while it remains present. Choose another device through obdesk to change that preference; old `switch-audio` / `audio-output` scripts that also call `sndioctl server.device` will fight it and should be left unbound. An app started with `AUDIODEVICE=snd/0` is pinned to that sub-device and will not follow `server.device`; restart it with `AUDIODEVICE` unset or set to `default`.

### HUD and memory footprint

The HUD is one line, for example:

```
Audio ThinkPad Dock U 100% < Firefox 50%
```

The `<` marks the active app currently selected as the volume target. Only apps with a live sndio stream are shown, so a stale `app/firefox.level` control no longer keeps Firefox in the HUD.

`Super+Shift+A` toggles a persistent HUD, and promotes a temporary HUD to persistent if one is showing. Volume keys, mute, and device switches also pop the HUD up automatically if it is hidden. A temporary HUD hides two seconds after the last adjustment; it does not stay up unless you explicitly turned it on. If the HUD is already up, an adjustment only refreshes it and resets the timer. Background polls never pop a hidden HUD up. The HUD process stays resident while hidden so it can reappear instantly, and exits only when toggled off.

Expect roughly 12 MB resident for `obdeskd` and 11-12 MB for `obhud`. That is mostly fixed runtime cost: Go reserves virtual memory and runs a garbage collector, while the HUD links Xlib, Xft, fontconfig, and FreeType. It is not a leak. To keep it modest, `obdeskd` uses a lower GC target, reads `dmesg` once instead of on every two-second poll, and the HUD keeps only one displayed line. Linker stripping (`-ldflags="-s -w"`) shrinks the binaries on disk but does not materially change resident memory.

To capture diagnostics for the next round of fixes:

```
sh tools/probe-audio.sh
```

It writes `~/obdesk-probe.txt` outside the repo. Do not commit that file.
