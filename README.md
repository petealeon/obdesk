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
```

The wrapper logs failures to `~/.obdesk/key.log`, which makes silent cwm failures diagnosable. `make install` is optional; running from the checkout is fine.

The xmenu theme lives in `etc/Xresources.snippet` and matches cwm's red border, black background, white text, and red selected highlight. `tools/restart-daemon.sh` merges it automatically; you can also run `xrdb -merge /absolute/path/to/obdesk/etc/Xresources.snippet` yourself.

Then:

- `Super+A` opens the audio menu.
- `Super+Shift+A` toggles the small HUD in the top-right corner.
- `./obctl state` prints current audio state as JSON.
- `./obctl set output.level 0.5` is the scriptable equivalent of a menu action.

### Keyboard navigation

`xmenu` is fully keyboard driven:

- Up/Down or Tab/Shift-Tab move through items.
- Home/End jump to the first/last item.
- Enter or Right opens a submenu or runs the selected item.
- Left or Escape goes back from a submenu; Escape at the top level closes the menu.
- Type letters to jump to a matching item; Backspace clears the search.
- 1-9 select the nth item directly.

### Volume keys

obdesk's own menu volume actions always target sndiod's current output. Your existing `~/bin/volume` script prefers the device saved in `~/.config/audio-device` (`snd/0`), so its keys keep adjusting internal audio. To make the keys follow the current output, rebind them to obdesk:

```
/absolute/path/to/obdesk/obctl set output.level +0.05
/absolute/path/to/obdesk/obctl set output.level -0.05
/absolute/path/to/obdesk/obctl set output.mute !
```

Alternatively set `~/.config/audio-device` to `default` and unset `AUDIODEVICE` so `~/bin/volume` uses the default sndio device.

### Physical device switching

Run `sh tools/setup-sndiod.sh` once. It sets `sndiod` flags to `-f rsnd/0 -f rsnd/1 -f rsnd/2 -f rsnd/3` and restarts it once. After that the device submenu lists every device sndiod exposes, using the exact name reported in `server.device=(...)`, and switches with `sndioctl server.device=N`: no `doas` and no `sndiod` restart per switch, so running playback moves to the new output immediately.

If the menu shows only one device, run the setup script. `obdeskd` polls every two seconds, so attached or removed devices appear without restarting the daemon.

To capture diagnostics for the next round of fixes:

```
sh tools/probe-audio.sh
```

It writes `~/obdesk-probe.txt` outside the repo. Do not commit that file.
