# obdesk

Small keyboard-driven audio overlay for OpenBSD 8.0 with cwm.

This is an experimental personal project. It is not production software, has no warranty, and may break your audio setup or your workflow. Use it only on a machine you are willing to fix by hand.

## Test on OpenBSD

Go and a C compiler are already in the OpenBSD base/ports setup here. You only need `xmenu`:

```
doas pkg_add xmenu
```

Clone, build, and start the daemon from the checkout:

```
git clone https://github.com/petealeon/obdesk.git
cd obdesk
make
./obdeskd &
```

cwm does not expand `$HOME` or run a shell. Bind the absolute path to `obctl` in your checkout:

```
bind-key 4-a   "/absolute/path/to/obdesk/obctl audio"
bind-key 4S-a  "/absolute/path/to/obdesk/obctl hud"
```

Optional: `make install` puts `obctl` in `~/.local/bin` and `obhud` in `~/.local/libexec/obdesk`. If `~/.local/bin` is in your cwm session PATH, the bindings can be:

```
bind-key 4-a   "obctl audio"
bind-key 4S-a  "obctl hud"
```

Then:

- `Super+A` opens the audio menu.
- `Super+Shift+A` toggles the small HUD.
- `./obctl state` prints current audio state as JSON.
- `./obctl set output.level 0.5` is the scriptable equivalent of a menu action.

To capture diagnostics for the next round of fixes:

```
sh tools/probe-audio.sh
```

It writes `~/obdesk-probe.txt` outside the repo. Do not commit that file.
