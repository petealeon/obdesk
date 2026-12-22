# obdesk

Small keyboard-driven audio and display overlay for OpenBSD 8.0 with cwm.

This is an experimental personal project. It is not production software, has no
warranty, and may break your audio setup or your workflow. Use it only on a
machine you are willing to fix by hand.

## What it does

- Shows the audio outputs that are actually connected, using the names sndiod
  reports for them. Unplugged devices disappear until they are connected again.
- Shows only applications that are currently running and have a live sndiod
  control. A closed application does not stay in the list as `(idle)`.
- Lets you switch output, adjust master volume or mute, and pick the application
  that the volume keys should follow.
- Draws a small HUD with the output, master level, the selected application, and
  a second line such as `Opening Firefox` while a watched application starts.
- Controls display layout through `xrandr`: place each connected output off,
  left, right, above, or mirrored, and pick a resolution that the display
  actually advertises.
- Works from cwm shortcuts, the cwm application menu, or a shell. Launchers do
  not need to be wrapped.

The overlay order is fixed:

```
Output Device
1.    Internal Audio
2. >> ThinkPad Dock U <<
3.    USB DAC

Master
>> Master  100%
     -
     +
     Mute

Applications
   Firefox      60%
>> mpv          90%
```

The device wrapped in `>> ... <<` is the one sndiod is currently using. For the
Master and Applications rows, a leading `>>` marks the current volume target.
Selecting a device switches immediately. Selecting an application makes the
volume keys follow that application.

## Requirements

OpenBSD 8.0 with sndio, a C compiler, Go, and X11/Xft (including `xrandr`).
The overlay menu (`obmenu`) and HUD are built from the checkout, so `xmenu` is
no longer required. The wallpaper chooser also needs Imlib2 and `feh`:

```
doas pkg_add imlib2 feh
```

The optional file picker, `fpicker`, is written in Odin. Everything else
builds without an Odin installation.

## Build

```
git clone https://github.com/petealeon/obdesk.git
cd obdesk
make
```

This builds:

- `obdeskd` - the session daemon
- `obctl` - the command-line client
- `obhud` - the tiny Xft HUD
- `obhold` - keeps sndiod's controls available when nothing is playing
- `obwaitwin` - waits for a launched application's first window
- `obmenu` - the audio and display overlay menu
- `obwall` - the full-screen wallpaper chooser

`fpicker`, the file picker, is Odin-only and is not part of `make`. Build it
separately with `make fpicker`; see [File picker](#file-picker).

`make install` is optional. It puts `obdeskd`, `obctl`, `obwall`, and
`tools/cycle-wallpaper` in `~/.local/bin`, and the helpers (`obhud`, `obhold`,
`obwaitwin`, `obmenu`) in `~/.local/libexec/obdesk`. Without installing, run
everything from the checkout; the daemon looks next to its own binary first.

## One-time sndiod setup

To expose all four local devices to sndiod:

```
sh tools/setup-sndiod.sh
```

This sets sndiod's flags to `-f rsnd/0 -f rsnd/1 -f rsnd/2 -f rsnd/3` and
restarts sndiod once. After that, switching outputs is just
`sndioctl server.device=N`: no `doas` and no sndiod restart per switch, and
running playback moves to the new output. Run it once, or when the device list
is wrong. Do not run it on every pull.

## Start in the X session

Start `obdeskd` once per X session, before `exec cwm`. The installer writes a
managed block into `~/.cwmrc` and `~/.xsession` with your checkout path filled
in:

```
make bind
```

`make bind` runs `sh tools/install-snippets.sh`. It backs up both files under
`~/.obdesk/backups`, replaces only the block between the `>>> obdesk` and
`<<< obdesk` markers, and inserts the session block immediately before
`exec cwm`. Re-run it after moving the checkout so the paths follow. Use
`--dry-run` to see the diff, `--replace` to comment out conflicting bindings in
`~/.cwmrc` (prefix `# obdesk-replaced:`, restored by `--uninstall`), `--check`
to verify the installed blocks, and `--uninstall` to remove them.

The session snippet is `etc/xsession.snippet`; after installation it looks like
this:

```
[ ! -r "$HOME/.Xresources" ] || xrdb -merge "$HOME/.Xresources"
mkdir -p "$HOME/.obdesk"
OBDESK_DIR="/path/to/obdesk"
"$OBDESK_DIR/obdeskd" >>"$HOME/.obdesk/obdeskd.log" 2>&1 &
"$OBDESK_DIR/tools/cycle-wallpaper" restore
```

To merge by hand instead, replace the `@OBDESK@` placeholder with the absolute
checkout path. The daemon starts `obhold` and uses `obwaitwin` automatically.
`OBDESK_HUD`, `OBDESK_HOLD`, `OBDESK_WAITWIN`, and `OBDESK_MENU` override the
helper paths if needed.

If you already call `cycle-wallpaper` from `~/.xsession`, change that line to
`cycle-wallpaper restore` so login reapplies the image picked in `obwall`
instead of advancing to the next one. `etc/xsession.snippet` also shows an
optional `obwall --cache` warm-up.

There is one theme source: `~/.Xresources`. `obhud` and `obmenu` both read
`xmenu.font`, `xmenu.foreground`, and `xmenu.background`; `obmenu` also reads
`xmenu.height`, `xmenu.borderWidth`, `xmenu.selbackground`, and
`xmenu.selforeground`. Keep the matching hex values in `~/.cwmrc` for cwm's own
menus.

## Canonical setup / recovering a regressed machine

obdesk owns its own binaries/helpers and the managed `obdesk` blocks in
`~/.cwmrc`, `~/.xsession`, and `~/.Xresources`. It does **not** own the rest of
your cwm/X setup (other key bindings, packages, system config, unrelated
dotfiles). If you use another OpenBSD bootstrap project, treat that as the base
system/desktop bootstrap and let obdesk be the canonical source only for the
obdesk audio/display/wallpaper/fpicker integration.

Before changing a live machine, capture state so you can diff/revert:

```sh
mkdir -p ~/obdesk-capture && cd ~/obdesk-capture
date > capture.txt
uname -a >> capture.txt
for f in ~/.cwmrc ~/.xsession ~/.Xresources ~/.profile ~/.xinitrc; do
  echo "== $f ==" >> capture.txt
  sed -n '1,260p' "$f" >> capture.txt 2>&1
done
ls -la ~/.obdesk >> capture.txt 2>&1
ps -axo pid,ppid,comm,args | egrep 'obdeskd|obhud|obhold|obwaitwin|fpicker|sndiod' >> capture.txt 2>&1 || true
command -v xrdb >/dev/null && xrdb -query | grep '^xmenu\.' >> capture.txt 2>&1 || true
command -v xrandr >/dev/null && xrandr --query >> capture.txt 2>&1 || true
command -v sndioctl >/dev/null && sndioctl -v >> capture.txt 2>&1 || true
```

Then, from the obdesk checkout on the OpenBSD machine:

```sh
git pull
doas pkg_add go imlib2 feh    # as needed; Odin only for fpicker
make clean && make
sh tools/install-snippets.sh --dry-run
sh tools/install-snippets.sh --replace   # or omit --replace to only warn
sh tools/doctor.sh
```

`install-snippets.sh` manages only the marked obdesk blocks and backs up edited
files under `~/.obdesk/backups`. `--replace` comments out conflicting `bind-key`
lines in `~/.cwmrc` (it prefixes them with `# obdesk-replaced:`; `--uninstall`
restores them). It does not remove unrelated non-obdesk setup.

After install:

1. Run `doas sh tools/setup-sndiod.sh` once if sndiod does not expose the
   devices you need (it restarts sndiod).
2. Merge/apply X resources in the live session if needed: `xrdb -merge ~/.Xresources`.
3. Restart obdesk: `sh tools/restart-daemon.sh`.
4. Reload cwm (`Ctrl+Alt+R` in the default cwm config) or log out/in so the new
   `~/.cwmrc` and `~/.xsession` are active.
5. If an old `~/bin/cycle-wallpaper` exists before this checkout on `PATH`,
   replace it with `tools/cycle-wallpaper` (or remove it). The old copy can
   drift from obwall state.
6. If the display goes dark after a bad layout, press `Super+Shift+X` (blind
   laptop-panel restore) or run `./obctl display-restore`.

Machine-specific values stay local: checkout path is filled into the managed
blocks by `install-snippets.sh`; wallpaper directory, sndiod device choices,
`~/.obdesk/display.json`, and `~/.obdesk/apps` are local state.

## After pulling on OpenBSD

From your checkout:

```sh
cd /path/to/obdesk
git pull
make clean
make
sh tools/restart-daemon.sh
sh tools/install-snippets.sh --check
```

`restart-daemon.sh` rebuilds, merges `~/.Xresources` into the live session,
stops the old daemon and helpers, starts the new daemon, and checks IPC. If you
use `obwall`, make sure `imlib2` is installed before building. Re-run
`make bind`/`install-snippets.sh` after moving the checkout so paths follow.

Quick checks:

- `sh tools/doctor.sh` reports managed blocks/binaries/runtime.
- `Super+A` opens the audio overlay; `Super+X` opens the display overlay.
- `Super+W` opens the wallpaper chooser; Enter applies the selected image.
- `./obctl state` shows `devices`, `apps`, `volume_target`, and
  `preferred_device` as JSON. `./obctl display-state` shows outputs, modes, and
  the current layout. `./obctl notices` shows active launch notices.
- `Super+Shift+A` toggles the HUD.
- `Super+Shift+X` turns the laptop panel back on if a TV-only layout goes dark.
- If the output drifts back, check `grep restored ~/.obdesk/obdeskd.log`.
- For a full diagnostic dump, run `sh tools/probe-audio.sh` and read
  `~/obdesk-probe.txt`. Do not commit that file.

## cwm bindings

cwm does not expand `$HOME` or run a shell, so bind the wrapper by absolute path.
The canonical list is in `etc/cwmrc.snippet`, with `@OBDESK@` standing for the
checkout path. `make bind` (or `sh tools/install-snippets.sh`) fills that in
and writes the managed block into `~/.cwmrc`. To merge by hand, replace
`@OBDESK@` with your absolute path:

```
bind-key 4-a   "@OBDESK@/tools/obdesk-key.sh audio"
bind-key 4-x   "@OBDESK@/tools/obdesk-key.sh display"
bind-key 4S-x  "@OBDESK@/tools/obdesk-key.sh display-restore"
bind-key 4S-a  "@OBDESK@/tools/obdesk-key.sh hud"
bind-key XF86Display "@OBDESK@/tools/obdesk-key.sh display"
bind-key 4-d   "@OBDESK@/tools/obdesk-key.sh devnext"
bind-key 4S-d  "@OBDESK@/tools/obdesk-key.sh devprev"
bind-key 4-0   "@OBDESK@/tools/obdesk-key.sh device 0"
bind-key 4-1   "@OBDESK@/tools/obdesk-key.sh device 1"
bind-key 4-2   "@OBDESK@/tools/obdesk-key.sh device 2"
bind-key 4-3   "@OBDESK@/tools/obdesk-key.sh device 3"
bind-key 4-w   "@OBDESK@/obwall"

bind-key XF86AudioRaiseVolume "@OBDESK@/tools/obdesk-key.sh volup"
bind-key XF86AudioLowerVolume "@OBDESK@/tools/obdesk-key.sh voldown"
bind-key XF86AudioMute        "@OBDESK@/tools/obdesk-key.sh mute"
```

The installer warns about existing `bind-key` lines outside the managed block
that use the same keys (for example old `~/bin/volume` or `audio-select`
bindings). `--replace` comments them out; `--uninstall` restores them.

In cwm, `4-1` means hold Super while pressing `1`; it is not a sequence. The
`device N` bindings use sndiod's device index, not the position in the menu.
After editing `~/.cwmrc`, reload cwm. The wrapper logs every invocation and any
failure to `~/.obdesk/key.log`; if a binding does nothing, check that log first.

`make install` changes the helper locations; the bindings still call
`tools/obdesk-key.sh` from the checkout, so keep the checkout path or copy the
wrapper as well.

## Wallpapers

`obwall` is a full-screen chooser for a directory of images. It shows a
scrolling 3x3 grid of 16:9 thumbnails, marks the wallpaper you are currently
using, and applies the selected one when you press Enter.

### Setup

1. Install the dependencies once:

   ```
   doas pkg_add imlib2 feh
   ```

2. Build it with the rest of obdesk:

   ```
   make
   ```

   `obwall` is built next to `obdeskd`. `make install` also puts it in
   `~/.local/bin`, along with the updated `cycle-wallpaper`.

3. Point it at your wallpapers. Without an argument it uses
   `~/Pictures/Wallpaper` if that directory exists, otherwise
   `~/Pictures/Wallpapers`. It reads only regular files directly in that one
   directory; subdirectories and hidden files are ignored. Override the
   location with `OBWALL_DIR` or a directory argument:

   ```
   OBWALL_DIR="$HOME/Pictures/Wallpaper" ./obwall
   ./obwall /path/to/wallpapers
   ```

4. Bind it in `~/.cwmrc` with an absolute path (or use `make bind`, which
   installs the managed block), then reload cwm:

   ```
   bind-key 4-w "/path/to/obdesk/obwall"
   command ob-wallpaper "/path/to/obdesk/obwall"
   ```

   The `command` line is optional and adds it to the cwm application menu.
   cwm does not expand `$HOME`, so use the full path.

5. Keep the cycle bindings in sync. If you have an older
   `~/bin/cycle-wallpaper`, replace it with the new script. The old version has
   no `restore` and only knows jpg/png/webp, so its index drifts from obwall
   once you add AVIF, HEIC, or JXL files:

   ```
   cp /path/to/obdesk/tools/cycle-wallpaper ~/bin/cycle-wallpaper
   chmod +x ~/bin/cycle-wallpaper
   ```

   The existing `Ctrl+Super+.` / `Ctrl+Super+,` bindings can then stay as they
   are. If `make install` put the new script in `~/.local/bin` but `~/bin`
   comes first in your `PATH`, the old copy still wins; copy it as above or
   point the bindings at the checkout.

6. Restore the choice at login. In `~/.xsession`, replace any bare
   `cycle-wallpaper` call with:

   ```
   cycle-wallpaper restore
   ```

   or call the checkout directly:

   ```
   "$HOME/dev/obdesk/tools/cycle-wallpaper" restore
   ```

   A bare `cycle-wallpaper` advances to the next image on every login, which
   loses the image you picked.

7. Check it before relying on the key binding:

   ```
   ./obwall --list     # print the scan order and filenames
   ./obwall --cache    # build every thumbnail once, without opening a window
   ./obwall            # open the chooser directly
   ```

### Controls

- Arrow keys or `hjkl` move the selection; `Tab` moves right.
- PageUp/PageDown move a screenful; Home/End jump to the ends.
- Enter or Space applies the image and closes the chooser.
- `r` rescans the directory; Escape or `q` closes without applying.
- The mouse selects with a click and applies with a double-click. The wheel
  scrolls.

### How it behaves

The window covers the monitor under the pointer and is override-redirect, so it
needs no cwm configuration beyond the key binding. Thumbnails are cached under
`~/.cache/obwall` (or `$XDG_CACHE_HOME/obwall`) and keyed by path, mtime, size,
and dimensions. On a cold cache the chooser prepares only the visible page
first, then fills in other rows as they scroll into view, so a large folder does
not delay the first frame. `obwall --cache` prebuilds the whole cache, and later
opens reuse it immediately. The chooser accepts `jpg`, `jpeg`, `png`, `webp`,
`avif`, `heic`, `heif`, and `jxl`.

Applying a wallpaper runs `feh --bg-fill --no-fehbg` and only then writes the
choice to `~/.local/state/cwm_wallpaper` and `~/.local/state/cwm_wallpaper_idx`
(or the same names under `$XDG_STATE_HOME`). `tools/cycle-wallpaper` reads the
same files, so the existing cycle bindings and the chooser never disagree.
`feh` must be on `PATH`.

## File picker

`fpicker` is a small keyboard-first file picker for the same X session. It
browses only `$HOME`, prints the chosen paths, and can run a command with them.
It reuses the `xmenu.*` resources, so it matches the menus and the HUD without
another theme file.

### Build

Odin is needed only for this tool:

```
make fpicker
```

That writes `./fpicker` next to the other binaries. `make install-fpicker` also
copies it to `~/.local/bin`. The build script adds the Xenocara library path on
OpenBSD automatically.

### Update on OpenBSD

From your checkout:

```sh
cd /path/to/obdesk
git pull
make fpicker
```

Make sure `~/.cwmrc` contains the toggle binding (`make bind` installs it),
then reload cwm:

```
bind-key C-slash "/path/to/obdesk/fpicker toggle"
```

Use the absolute path to your checkout. `Ctrl+/` hides the running picker; pressing it again
shows and focuses it. The picker must already be running, so start it once
from a terminal or the `Super+P` wrapper before using the toggle key. Use the
test checklist below to verify close, move, resize, grouping, and the first
paint.

### Run

```
./fpicker                       # start in $HOME
./fpicker "$HOME/Documents"     # start in a directory under $HOME
./fpicker --print0 | xargs -0   # NUL-separated output
./fpicker --exec 'mpv %f'       # run a command on the choice
```

A starting directory outside `$HOME` is refused. With no `--print0` or
`--exec`, Enter prints the chosen paths one per line. If nothing is marked,
the row under the cursor is used.

`--exec` substitutes placeholders before running the command through
`/bin/sh -c`:

- `%f` - the path under the cursor, or the first marked path
- `%F` - every marked path, or the current row if nothing is marked
- `%d` - the current directory
- `%%` - a literal `%`

Each substituted path is single-quoted. If the command has no placeholder, the
chosen paths are appended.

### Controls

The two footer lines stay visible while the picker is open and list the main
keys; this section is the full reference.

- Up/Down move; PageUp/PageDown move a screenful; Home/End jump to the ends.
- Type to filter the current directory. Matching is a case-insensitive
  substring of the file name.
- Tab marks or unmarks the current row.
- Backspace edits the filter, or goes to the parent directory when the filter
  is empty. It stops at `$HOME`.
- Enter opens a directory, or chooses files and exits.
- `>` opens the action prompt; type a command and press Enter.
- Ctrl+O shows or hides dotfiles.
- Escape clears the filter, then quits. Ctrl+C and Ctrl+Q quit from anywhere.
- The mouse selects with a click and opens with a double-click; the wheel
  scrolls.

Marks are per directory: changing directory clears them, because the output is
always relative to the directory on screen.

### cwm window behavior

`fpicker` creates a normal managed window: `WM_CLASS` is `fpicker`/`fpicker`,
it advertises `WM_DELETE_WINDOW`, and it does not set override-redirect. cwm
therefore treats it like any other application window.

The default cwm bindings apply:

- `Ctrl+Alt+x` (`CM-x`) closes the picker.
- `Alt+Left-drag` (`M-M1`) moves it.
- `Alt+Middle-drag` (`M-M2`) resizes it.
- `Ctrl+Alt+g` (`CM-g`) toggles its group membership.
- `Ctrl+Alt+1` (`CM-1`) hides or shows group 1.
- `Alt+Tab` (`M-Tab`) cycles through windows, including the picker.
- `Alt+grave` (`M-grave`) cycles through windows of the same class.

To place the picker in a group automatically, add its class to `~/.cwmrc`:

```
autogroup 1 fpicker
```

The picker accepts focus from cwm and never calls `XSetInputFocus` itself, so
cwm's current-window tracking stays consistent.

### Toggle from cwm

`fpicker toggle` is a one-line client that asks cwm to hide or show the running
instance:

```
./fpicker toggle
```

Bind it with an absolute path, because cwm does not expand `$HOME`:

```
bind-key C-slash "/path/to/obdesk/fpicker toggle"
```

cwm grabs `Ctrl+/` globally, so the picker never receives that key; the
binding runs the toggle client instead. The picker must already be running.
If the client cannot find the socket it prints `is fpicker running?`.

The client sends `TOGGLE` over the Unix socket. The picker hides itself with
`WM_CHANGE_STATE`/`IconicState`, which cwm handles as a real hide, and shows
itself with `_NET_ACTIVE_WINDOW`, which cwm handles by mapping and focusing the
window. It does not unmap itself behind cwm's back.

To start the picker with an action from cwm, use the wrapper. cwm splits a
`bind-key` command on whitespace and does not process quotes, so `--exec '...'`
cannot be written directly in `~/.cwmrc`:

```
bind-key 4-p "/path/to/obdesk/tools/fpicker-exec.sh mpv"
```

`tools/fpicker-exec.sh` runs the picker with `--exec` and appends the chosen
paths to the command.

### Test checklist

After building with `make fpicker`:

1. Launch `./fpicker`. The file list and both footer help lines must appear
   immediately, before any key press.
2. `xprop -name fpicker WM_CLASS WM_PROTOCOLS WM_NORMAL_HINTS WM_HINTS` should
   show class `fpicker`/`fpicker`, `WM_DELETE_WINDOW`, and normal size hints.
3. Move with `Alt+Left-drag`; resize with `Alt+Middle-drag`. Rows and the
   footer must reflow.
4. Close with `Ctrl+Alt+x`. The process must exit without printing a path.
5. Group with `Ctrl+Alt+g`, then hide/show group 1 with `Ctrl+Alt+1`.
6. Bind `Ctrl+/` as shown above, reload cwm, launch the picker, and press
   `Ctrl+/` twice. The first press hides it; the second shows and focuses it.
7. Check that Tab marks a row, Backspace edits the filter and then goes to the
   parent directory, and Enter prints the selected path.

### Confinement

On OpenBSD the picker unveils `$HOME` read-only, plus `/usr` and `/etc` for
locale and font data, then pledges `stdio rpath unix proc exec`. It never opens
user files for writing. `execve` drops unveils, so a command started by
`--exec` runs with the normal filesystem view. Browsing is also clamped to
`$HOME` in the UI, including Backspace at the top.

## Keyboard use in the overlay

The overlay menu (`obmenu`) is fully keyboard driven:

- Up/Down or Tab/Shift-Tab move through rows.
- Home/End jump to the first/last row.
- PageUp/PageDown move a screenful.
- Enter or Right applies the highlighted row.
- Escape closes the menu.
- Typing letters selects the first matching label.
- 1-9 select the corresponding numbered output device immediately, applying it
  and closing the menu. The device rows are the only selectable rows that start
  with a number.

Digit selection works from inside the overlay as well as from the `Super+0`
through `Super+3` bindings. The overlay grabs the keyboard and pointer while it
is open, so cwm's global bindings do not fire inside it. Clicking a row selects
it, clicking outside closes the menu, and the wheel moves the selection.

## Volume behavior

The volume keys follow the marked target:

- If `Master` is marked, they change `output.level`.
- If an application is marked, they change that application's level.
- When the application exits, the target falls back to `Master`.
- Every adjustment is a 5% step.

The `-`, `+`, and mute rows under `Master` always change the master output, even
when an application is the marked target. Selecting the `Master` row makes the
volume keys follow master again. There are no per-application `+`/`-` rows in the
trimmed menu; select the application, then use the volume keys.

Remove or rebind any old scripts that also adjust audio (`~/bin/volume`,
`~/bin/switch-audio`, `~/bin/audio-output`, or `AUDIODEVICE=snd/0`). Two handlers
for the same key make the level jump by roughly double the step, which looks
like an obdesk bug. `~/.obdesk/key.log` records every wrapper call.

The raw equivalent commands are:

```
./obctl volume up
./obctl volume down
./obctl volume mute
./obctl device 2
./obctl set output.level 0.5
```

## Display

The same daemon and overlay handle RandR outputs through `xrandr`. `Super+X` or
`XF86Display` (often Fn+F7 on ThinkPads) opens the display overlay.

The internal panel is the base display while it is on. Every other output is
placed `Off`, `Left`, `Right`, `Above`, or `Mirror` relative to the base.
Choosing a position turns the output on; there is no separate on action. When
the internal panel is off, the first enabled external output becomes the base.

The laptop panel can only be turned off when an external display is connected,
enabled, currently displaying, and has a usable mode to become primary. A
connected but disabled or mode-less external is not enough. The overlay marks
the blocked row as `Off (no external display is on and usable)`. The same rule
prevents turning off any other output if no remaining display can take over.

A remembered laptop-off lasts only for the current daemon session. On startup
obdesk turns the internal panel back on, so a docked reboot with an idle TV
cannot leave you with a dark laptop. If the external later disappears during
the same session, the next display refresh also restores the laptop panel.

Each output gets resolution rows generated from its advertised modes:
native/preferred, 4K (4096x2160 or 3840x2160), 1440p, 1080p, and 720p. There is
one row per resolution, preferring 60 Hz and otherwise the highest advertised
rate. Interlaced modes are ignored. The current mode is added if no bucket covers
it. On the Philips TV this gives 1920x1080 60Hz (native, 1080p), 3840x2160 30Hz
(4K), and 1280x720 60Hz (720p).

Each external output's position and resolution are remembered in
`~/.obdesk/display.json`, so a docked display returns to the same position when
it is reconnected. The laptop's `off` state is not restored across daemon
restarts; it comes back on. A display seen for the first time stays off until
you place it. obdesk does not poll `xrandr` in the background: it refreshes when
you open the display overlay or run a display command, and reasserts the
remembered layout at that point. This avoids periodic X server stalls on
OpenBSD. The trade-off is that an unplugged TV is only noticed on the next
refresh, not immediately.

If a TV-only layout goes dark, `Super+Shift+X` runs `display-restore`, which
turns the internal panel back on without needing to see the overlay. A TV that
is powered off but still reported as connected by the dock cannot be detected
by `xrandr`; use the recovery key in that case.

Display changes never start the HUD. The screens show the result, and the
overlay shows the current layout when you open it.

```
./obctl display
./obctl display-state
./obctl display-restore
./obctl display-position eDP-1 on
./obctl display-position DP-2-3 above
./obctl display-resolution DP-2-3 3840x2160 30
./obctl display-resolution DP-2-3 1920x1080
```

## Launch indicator

`obdeskd` polls `ps` once per second for a small watch list. On the first poll it
records a baseline, so applications that were already running when the daemon
started do not trigger a notice. When a watched process appears, the HUD shows a
second line:

```
Audio ThinkPad Dock U 100% < Firefox 60%
Opening Firefox
```

The line clears as soon as `obwaitwin` sees a viewable window belonging to the
process (by `_NET_WM_PID`) or matching its `WM_CLASS`. If the process exits
without opening a window, the notice clears early. If no window appears within
120 seconds, the notice clears at the timeout. Multiple launches share the line,
for example `Opening Firefox, Thunderbird`.

The watcher does not wrap launchers, so it works from cwm shortcuts, the cwm
application menu, or a shell.

The default watch list is:

```
firefox       Firefox
thunderbird   Thunderbird
chrome        Chrome
chromium      Chromium
soffice       LibreOffice
gimp          GIMP
inkscape      Inkscape
mpv           mpv
vlc           VLC
```

Matching is a case-insensitive prefix on the process name, so `gimp` also
matches `gimp-2.10`. Extend the list in `~/.obdesk/apps`; see
`etc/apps.example`:

```
# comm=Label, or just comm
signal-desktop=Signal
krita
```

Restart `obdeskd` after editing the file. Bare names are capitalized for
display. The daemon ignores children and helper processes of an application it
has already noticed, and it re-checks `comm` changes so a short-lived `sh` that
execs the real program is detected.

A 400 ms debounce hides the notice when the window opens almost immediately, so
fast applications do not flash the HUD. If the HUD is already persistent or
showing a volume change, the notice uses the existing HUD instead of starting a
second one. Toggling the HUD off while a launch is pending suppresses the notice
until it clears; the keepalive does not force the HUD back on.

If `obwaitwin` is missing, the daemon logs it and clears the notice after two
seconds. `make` builds it next to `obdeskd`; `make install` puts it in
`~/.local/libexec/obdesk`.

## HUD

The HUD sits in the top-right corner unless `OBDESK_HUD_POS=top-left` is set.
It has one audio line:

```
Audio ThinkPad Dock U 100% < Firefox 60%
```

The `< App N%` suffix appears when an application is the volume target. When
`Master` is the target, every live application is shown compactly. The optional
second line is the launch notice.

`Super+Shift+A` toggles a persistent HUD and promotes a temporary HUD to
persistent. Volume keys, mute, and device switches pop the HUD up automatically
if it is hidden. A temporary HUD hides two seconds after the last adjustment. A
HUD started only for a launch notice closes as soon as the last notice clears.
Background polling never pops a hidden HUD up.

Expect roughly 12 MB resident for `obdeskd` and 11-12 MB for `obhud`. That is
mostly fixed runtime cost: Go reserves virtual memory and runs a garbage
collector, while the HUD links Xlib, Xft, fontconfig, and FreeType. The HUD
keeps only the two visible lines.

## Device details

`obdeskd` polls every two seconds. A newly attached device appears without
restarting the daemon; an unplugged one disappears. The list uses the display
string from `server.device=(...)` when sndiod has one, with dmesg used only to
identify hardware sndiod has not opened yet and to drop nodes that were
detached. A device that sndiod only opens on demand can therefore show a dmesg
description until it is selected; once it has been used, its sndiod name is
shown.

The daemon remembers the output you chose through obdesk as the preferred
device. If sndiod later migrates back to device 0 while the preferred device is
still present, the daemon re-applies it a bounded number of times. Choose
another device through obdesk to change the preference. Old `switch-audio` /
`audio-output` scripts that also call `sndioctl server.device` will fight it and
should be left unbound.

## Troubleshooting

- **Only one device:** run `sh tools/setup-sndiod.sh` once.
- **No controls while nothing is playing:** make sure `obhold` is running. The
  daemon starts it automatically; check `pgrep -lf obhold`. If a control-only
  hold still leaves the device list empty on your sndiod build, restart the
  daemon with `OBDESK_HOLD_PLAYBACK=1` to hold the device with an inaudible
  playback stream.
- **Volume jumps by about 15%:** remove duplicate key handlers. Check
  `~/.obdesk/key.log` for two wrapper calls per key press.
- **Overlay has the wrong theme:** `xrdb -query | grep '^xmenu\.'` should print
  the shared block. `restart-daemon.sh` merges `~/.Xresources` into the live
  session.
- **Launch notice never appears:** confirm the process name with
  `ps -axo comm=` and add it to `~/.obdesk/apps`. Check that `obwaitwin` was
  built.
- **No HUD:** check `~/.obdesk/obdeskd.log`; the daemon looks for `obhud` next
  to itself and in `~/.local/libexec/obdesk`.
- **Both screens are dark:** press `Super+Shift+X` to run `display-restore`.
  From another terminal, run `./obctl display-restore` or
  `./obctl display-position eDP-1 on`. If neither works, remove
  `~/.obdesk/display.json` and restart the daemon.
- **Display overlay reports an error:** run `xrandr --query` in the same session
  and check that `DISPLAY` is set. obdesk shells out to `xrandr`; it does not
  link X libraries itself.
- **Display not listed:** only connected outputs appear. Check the cable or dock,
  then run `./obctl display-state`. A connected output that is off still appears
  in the list.
- **Fn+F7 does nothing:** `Super+X` should still open the overlay. Check that
  your active `~/.cwmrc` has the `XF86Display` binding and reload cwm; updating
  the repo snippet does not reload cwm. Run `xev -event keyboard`, press Fn+F7,
  and bind the keysym it actually reports if it is not `XF86Display`. If
  `~/.obdesk/key.log` has no `obctl display` entry, cwm never ran the binding.
- **Mirror fails:** the base and mirrored outputs need a mode both support.
  1080p is the usual safe choice.
- **`Super+W` does nothing:** confirm cwm was reloaded after editing
  `~/.cwmrc`, and that the binding uses an absolute path to `obwall`. Run
  `./obwall` from a terminal to see any startup error. The chooser grabs the
  keyboard while it is open; Escape or `q` releases it.
- **A tile shows `...` or `unreadable`:** run `./obwall --cache` from the
  checkout. It prints the file it cannot decode. Check that `imlib2` and the
  matching loader package are installed. A renamed image still works if
  Imlib2's content sniffer recognizes it, which is how the AVIF file named
  `CameroSS.jpg` loads.
- **The grid is empty:** check that the directory contains regular files with
  one of the accepted extensions, not subdirectories. Run `./obwall --list` to
  see what was scanned, or pass the directory explicitly.
- **Login shows a different wallpaper than the one picked:** `~/.xsession` is
  probably still calling a bare `cycle-wallpaper`, which advances to the next
  image. Change it to `cycle-wallpaper restore`, and run
  `command -v cycle-wallpaper` to confirm that the new script is the one your
  `PATH` resolves.
- **Wrong chooser theme:** the chooser reads the same `xmenu.*` resources as the
  HUD. Check `xrdb -query | grep '^xmenu\.'` and merge `~/.Xresources` as shown
  in the session snippet.

Diagnostics:

```
sh tools/probe-audio.sh    # writes ~/obdesk-probe.txt
sh tools/probe-display.sh  # appends xrandr output to ~/obdesk-display-probe.txt
sh tools/smoke-audio.sh    # non-interactive checks and a short checklist
```

The probe file is outside the repository and must not be committed.

## Known limitations

- Experimental; validate it on your own machine before relying on it.
- `sndiod` can keep an application's control after the application stops
  producing audio. obdesk hides the control when the process is gone, but a
  running and paused application can still appear.
- The setup script exposes four devices (`rsnd/0..3`). Edit it if you need more.
- Launch detection is process-name based, with a one-second polling interval. A
  program whose name is not on the watch list gets no launch notice. If an
  application is already running and a second launch only opens a window in the
  existing process, no new process appears, so no notice is shown.
- An app started with `AUDIODEVICE=snd/0` is pinned to that sub-device and will
  not follow `server.device`; restart it with `AUDIODEVICE` unset or set to
  `default`.
- No per-application mute and no input-device section; the overlay is deliberately
  limited to output, master, and live applications.
- No rotation, reflection, scaling, panning, or arbitrary positioning. Each
  external output is off, left, right, above, or mirrored.
- Display resolutions are limited to native plus the 4K, 1440p, 1080p, and 720p
  buckets. Pick another mode with `xrandr` by hand if you need it.
- A powered-off TV can still be reported as connected and enabled. `xrandr`
  has no per-output signal check here, so obdesk cannot detect that the screen
  is actually dark. `Super+Shift+X` restores the laptop panel.
- Layout reassertion is bounded like the audio preferred-device logic. An
  external script that also calls `xrandr` will fight obdesk.
- `obwall` uses `feh` to apply a wallpaper, so `feh` must be on `PATH`. It only
  watches one directory and does not recurse into subdirectories.
- Thumbnails are cached by path, mtime, and size. Replacing an image without
  changing either, or moving the collection, leaves old cache entries behind;
  they are ignored rather than cleaned up.
