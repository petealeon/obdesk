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

After each rebuild, restart the daemon with:

```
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

Then:

- `Super+A` opens the audio menu.
- `Super+Shift+A` toggles the small HUD.
- `./obctl state` prints current audio state as JSON.
- `./obctl set output.level 0.5` is the scriptable equivalent of a menu action.

The device submenu lists only the values sndiod exposes through `server.device`. Switching physical audio devices still uses your existing `switch-audio` script; obdesk v1 does not call `doas`.

To capture diagnostics for the next round of fixes:

```
sh tools/probe-audio.sh
```

It writes `~/obdesk-probe.txt` outside the repo. Do not commit that file.
