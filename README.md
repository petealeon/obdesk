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
sh tools/restart-daemon.sh
xrdb -merge ~/.Xresources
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

The optional xmenu theme in `etc/cwmrc.snippet` matches cwm's red border, black background, white text, and red selected highlight. Merge it into `~/.Xresources` and run `xrdb -merge ~/.Xresources`.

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

### Physical device switching

The device submenu lists every attached `/dev/audioN` device found in `dmesg`, labelled from the hardware description (for example `Internal`, `Dock`, and `USB audio interface`). Selecting one restarts `sndiod` on that device.

obdesk uses `doas -n` so a missing permission fails visibly instead of hanging on a password prompt. If `doas` does not already allow it, add a rule such as:

```
permit nopass peter as root cmd /usr/sbin/rcctl
```

Narrow the rule if you prefer. Alternatively set `OBDESK_SWITCH_AUDIO` to a non-interactive script that accepts the device number.

To capture diagnostics for the next round of fixes:

```
sh tools/probe-audio.sh
```

It writes `~/obdesk-probe.txt` outside the repo. Do not commit that file.
