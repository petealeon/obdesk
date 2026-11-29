# obdesk

Small keyboard-driven audio overlay for OpenBSD 8.0 with cwm.

This is an experimental personal project. It is not production software, has no warranty, and may break your audio setup or your workflow. Use it only on a machine you are willing to fix by hand.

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

Start `obdeskd` once per X session. Add this to `~/.xsession` before `exec cwm` (see `etc/xsession.snippet`):

```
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

The xmenu theme lives in `etc/Xresources.snippet` and matches cwm's red border, black background, white text, and red selected highlight. `tools/restart-daemon.sh` merges it automatically; you can also run `xrdb -merge /absolute/path/to/obdesk/etc/Xresources.snippet` yourself.

Then:

- `Super+A` opens the audio menu.
- `Super+Shift+A` toggles the one-line HUD in the top-right corner.
- `Super+D` / `Super+Shift+D` cycle output devices without opening a menu.
- `./obctl state` prints current audio state as JSON.
- `./obctl set output.level 0.5` is the scriptable raw sndioctl equivalent.

### Main overlay

The first entries are the physical outputs. Each label starts with its xmenu number (1, 2, 3, ...) and its sndiod index in brackets (`[0]`, `[1]`, ...), and the current device is marked `*current`. Below them are:

- `Master` with `-`, `+`, and quick `25% 50% 75% 100%` levels.
- `Applications` with per-app `-5%` / `+5%`.
- `Output Device` showing the current device and level.
- `Input`, with actions only when sndiod exposes them.
- `Details >`, a pop-out containing the raw `sndioctl` lines.

The line prefixed with `>` in `Master` or `Applications` is the target that the volume keys control. Selecting an app line makes its volume keys adjust that app; if the app disappears, the target falls back to `Master`. `Mute` still toggles sndiod's master output mute.

### Keyboard navigation

`xmenu` is fully keyboard driven:

- Up/Down or Tab/Shift-Tab move through items.
- Home/End jump to the first/last item.
- Enter or Right opens a submenu or runs the selected item.
- Left or Escape goes back from a submenu; Escape at the top level closes the menu.
- Type letters to jump to a matching item; Backspace clears the search.
- 1-9 highlight the nth item.

Because xmenu 4.6.1 only highlights on a number key, press Enter to activate. The device entries are first, so `1` highlights device `[0]`, `2` highlights `[1]`, and so on. Typing `0` finds the `[0]` entry, and typing `n` finds `next output device`. For true one-key switching, use the global `Super+D` / `Super+Shift+D` bindings or bind digits directly:

```
bind-key 4-0 "/absolute/path/to/obdesk/tools/obdesk-key.sh device 0"
bind-key 4-1 "/absolute/path/to/obdesk/tools/obdesk-key.sh device 1"
bind-key 4-2 "/absolute/path/to/obdesk/tools/obdesk-key.sh device 2"
```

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

If the menu shows only one device, run the setup script. `obdeskd` polls every two seconds, so attached or removed devices appear without restarting the daemon.

### HUD and memory footprint

The HUD is one line, for example:

```
Audio ThinkPad Dock U 100% < Firefox 50%
```

The `<` marks the app currently selected as the volume target. The HUD process starts only while the HUD is enabled, then exits when you toggle it off.

Expect roughly 12 MB resident for `obdeskd` and 11-12 MB for `obhud`. That is mostly fixed runtime cost: Go reserves virtual memory and runs a garbage collector, while the HUD links Xlib, Xft, fontconfig, and FreeType. It is not a leak. To keep it modest, `obdeskd` uses a lower GC target, reads `dmesg` once instead of on every two-second poll, and the HUD keeps only one displayed line. Linker stripping (`-ldflags="-s -w"`) shrinks the binaries on disk but does not materially change resident memory.

To capture diagnostics for the next round of fixes:

```
sh tools/probe-audio.sh
```

It writes `~/obdesk-probe.txt` outside the repo. Do not commit that file.
