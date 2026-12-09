// fpicker - a small keyboard-first file picker for OpenBSD / Xenocara / cwm.
//
// v1: directory browsing, type-to-filter, multi-select, `>` action prompt,
// newline or `--print0` output, `--exec`, and `fpicker toggle` over a socket.
// No copy/move, no second pane: the IPC shape leaves room for both later.
package main

import "core:c"
import "core:fmt"
import "core:mem"
import "core:os"
import "core:strings"
import "core:sys/posix"
import "vendor:x11/xlib"

Mode :: enum {
	list,
	command,
}

App :: struct {
	dpy:    ^xlib.Display,
	win:    xlib.Window,
	root:   xlib.Window,
	visual: ^xlib.Visual,
	cmap:   xlib.Colormap,
	screen: c.int,

	font:   ^Xft_Font,
	xft:    rawptr,
	bg:     Xft_Color,
	fg:     Xft_Color,
	dim:    Xft_Color,
	sel_bg: Xft_Color,
	sel_fg: Xft_Color,
	accent: Xft_Color,

	home: string,
	cwd:  string,

	entries:  []Entry,
	selected: map[string]bool,

	filter_buf: [256]u8,
	filter_len: int,
	cmd_buf:    [2048]u8,
	cmd_len:    int,
	mode:       Mode,

	cursor:       int,
	scroll:       int,
	show_hidden:  bool,
	last_click:   xlib.Time,
	last_row:     int,
	mapped:       bool,
	activated:    bool,
	win_x:        int,
	win_y:        int,
	win_w:        int,
	win_h:        int,
	close_atom:   xlib.Atom,
	active_atom:  xlib.Atom,

	print0:    bool,
	exec_cmd:  string,
	status:    string,
	ipc_fd:    posix.FD,
	running:   bool,

	dir_backing: [1 << 20]u8,
	dir_arena:   mem.Arena,
	dir_alloc:   mem.Allocator,

	matches_buf: [32768]int,
	match_count: int,
}

app: App
chosen_buf: [256]string

USAGE := "usage: fpicker [--print0] [--exec 'CMD'] [DIR]\n" +
	"       fpicker toggle\n"

main :: proc() {
	home := os.get_env_alloc("HOME", context.allocator)
	if home == "" {
		home = "/tmp"
	}
	for len(home) > 1 && home[len(home) - 1] == '/' {
		home = home[:len(home) - 1]
	}
	app.home = home

	start_dir := home
	i := 1
	for i < len(os.args) {
		a := os.args[i]
		switch a {
		case "toggle":
			os.exit(ipc_client(home))
		case "--print0":
			app.print0 = true
		case "--exec":
			if i + 1 >= len(os.args) {
				fmt.eprint("--exec needs a command\n")
				fmt.eprint(USAGE)
				os.exit(2)
			}
			i += 1
			app.exec_cmd = os.args[i]
		case "-h", "--help":
			fmt.print(USAGE)
			return
		case:
			if len(a) > 0 && a[0] == '-' {
				fmt.eprintf("fpicker: unknown option %s\n", a)
				fmt.eprint(USAGE)
				os.exit(2)
			}
			start_dir = a
		}
		i += 1
	}

	if len(start_dir) == 0 || start_dir[0] != '/' {
		start_dir = strings.concatenate({home, "/", start_dir}, context.allocator)
	}
	if !within_home(start_dir) {
		fmt.eprintf("fpicker: %s is outside $HOME (%s)\n", start_dir, home)
		os.exit(2)
	}

	// X and the control socket come up before pledge so that fontconfig and
	// the runtime directory can do their one-time setup.
	if init_x() != 0 {
		os.exit(1)
	}
	defer shutdown_x()

	app.ipc_fd = ipc_server_init(home)
	if c.int(app.ipc_fd) < 0 {
		os.exit(1)
	}

	mem.arena_init(&app.dir_arena, app.dir_backing[:])
	app.dir_alloc = mem.arena_allocator(&app.dir_arena)
	change_dir(start_dir)
	app.running = true
	app.last_row = -1

	// A client that disconnects mid-write must not kill the picker.
	_ = posix.signal(.SIGPIPE, auto_cast posix.SIG_IGN)

	sandbox_start(home)

	// Paint before mapping so the first frame is already populated, and let
	// MapNotify / Expose repaint once cwm has placed the window.
	draw()
	show_window()
	event_loop()
}

init_x :: proc() -> c.int {
	_ = posix.setlocale(.ALL, "") // so XLookupString sees the user locale

	app.dpy = xlib.OpenDisplay(nil)
	if app.dpy == nil {
		fmt.eprintln("fpicker: cannot open display")
		return -1
	}

	app.screen = xlib.DefaultScreen(app.dpy)
	app.root = xlib.RootWindow(app.dpy, app.screen)
	app.visual = xlib.DefaultVisual(app.dpy, app.screen)
	app.cmap = xlib.DefaultColormap(app.dpy, app.screen)

	load_theme()

	attr: xlib.XWindowAttributes
	xlib.GetWindowAttributes(app.dpy, app.root, &attr)
	app.win_w = min(900, max(320, int(attr.width) - 80))
	app.win_h = min(620, max(240, int(attr.height) - 80))
	app.win_x = max(0, (int(attr.width) - app.win_w) / 2)
	app.win_y = max(0, (int(attr.height) - app.win_h) / 2)

	wa: xlib.XSetWindowAttributes
	wa.background_pixel = uint(app.bg.pixel)
	// A normal, managed cwm window: cwm owns placement, focus, close/move/resize
	// and group membership. `fpicker toggle` asks cwm to hide/show it.
	wa.event_mask = xlib.EventMask{
		.KeyPress, .Exposure, .StructureNotify, .FocusChange,
		.ButtonPress, .ButtonRelease, .PointerMotion,
	}
	app.win = xlib.CreateWindow(
		app.dpy, app.root, c.int(app.win_x), c.int(app.win_y),
		u32(app.win_w), u32(app.win_h), 1,
		xlib.DefaultDepth(app.dpy, app.screen), xlib.WindowClass.InputOutput, app.visual,
		xlib.WindowAttributeMask{.CWBackPixel, .CWEventMask}, &wa,
	)

	xlib.StoreName(app.dpy, app.win, "fpicker")
	class := xlib.XClassHint{res_name = "fpicker", res_class = "fpicker"}
	xlib.SetClassHint(app.dpy, app.win, &class)

	// Ask cwm to place the picker where we want it, and keep it usable when
	// the user resizes it. cwm honours USPosition for new windows.
	hints: xlib.XSizeHints
	hints.flags = xlib.SizeHints{.USSize, .USPosition, .PMinSize}
	hints.x = c.int(app.win_x)
	hints.y = c.int(app.win_y)
	hints.width = c.int(app.win_w)
	hints.height = c.int(app.win_h)
	hints.min_width = 360
	hints.min_height = 220
	xlib.SetWMNormalHints(app.dpy, app.win, &hints)

	// InputHint lets cwm give the picker keyboard focus directly; StateHint
	// tells cwm the initial state is normal (visible).
	wm_hints: xlib.XWMHints
	wm_hints.flags = xlib.WMHints{.InputHint, .StateHint}
	wm_hints.input = true
	wm_hints.initial_state = .NormalState
	xlib.SetWMHints(app.dpy, app.win, &wm_hints)

	app.close_atom = xlib.InternAtom(app.dpy, "WM_DELETE_WINDOW", false)
	atom := app.close_atom
	xlib.SetWMProtocols(app.dpy, app.win, &atom, 1)
	app.active_atom = xlib.InternAtom(app.dpy, "_NET_ACTIVE_WINDOW", false)

	app.xft = DrawCreate(app.dpy, app.win, app.visual, app.cmap)
	return 0
}

shutdown_x :: proc() {
	if app.xft != nil {
		DrawDestroy(app.xft)
	}
	if app.font != nil {
		FontClose(app.dpy, app.font)
	}
	ColorFree(app.dpy, app.visual, app.cmap, &app.bg)
	ColorFree(app.dpy, app.visual, app.cmap, &app.fg)
	ColorFree(app.dpy, app.visual, app.cmap, &app.dim)
	ColorFree(app.dpy, app.visual, app.cmap, &app.sel_bg)
	ColorFree(app.dpy, app.visual, app.cmap, &app.sel_fg)
	ColorFree(app.dpy, app.visual, app.cmap, &app.accent)
	if app.win != 0 {
		xlib.DestroyWindow(app.dpy, app.win)
	}
	if app.dpy != nil {
		xlib.CloseDisplay(app.dpy)
	}
}

// Theme comes from the same xmenu.* X resources as obdesk's helpers, so the
// picker inherits the user's existing font and palette without a new config.
load_theme :: proc() {
	font_name := resource_or("xmenu.font", "IBMPlexMono:pixelsize=16:antialias=true")
	fg_name := resource_or("xmenu.foreground", "#f4f4f4")
	bg_name := resource_or("xmenu.background", "#161616")
	dim_name := resource_or("xmenu.dim", "#8a8a8a")
	sel_bg_name := resource_or("xmenu.selection", "#3b3b3b")
	sel_fg_name := resource_or("xmenu.selectionForeground", "#f4f4f4")
	accent_name := resource_or("xmenu.accent", "firebrick")

	app.font = FontOpenName(app.dpy, app.screen, cstr(font_name))
	if app.font == nil {
		app.font = FontOpenName(app.dpy, app.screen, "mono:pixelsize=16")
	}
	if app.font == nil {
		fmt.eprintln("fpicker: cannot load a font")
		// No font at all: draw will no-op, but X stays up for debugging.
		app.font = nil
	}

	colors := []struct {
		name: string,
		slot: ^Xft_Color,
	}{
		{bg_name, &app.bg}, {fg_name, &app.fg}, {dim_name, &app.dim},
		{sel_bg_name, &app.sel_bg}, {sel_fg_name, &app.sel_fg},
		{accent_name, &app.accent},
	}
	for c in colors {
		if !ColorAllocName(app.dpy, app.visual, app.cmap, cstr(c.name), c.slot) {
			// Fall back to black/white; allocation failure is not fatal.
			_ = ColorAllocName(app.dpy, app.visual, app.cmap, "#000000", c.slot)
		}
	}
}

// The resource database is built once and kept for the process lifetime.
// XrmDestroyDatabase is not bound in vendor:x11/xlib, and one database is a
// negligible leak for a short-lived picker.
theme_db: xlib.XrmDatabase
theme_db_loaded: bool

resource_or :: proc(key: string, fallback: string) -> string {
	if !theme_db_loaded {
		theme_db_loaded = true
		if rs := xlib.ResourceManagerString(app.dpy); rs != nil {
			theme_db = xlib.XrmGetStringDatabase(rs)
		}
	}
	if theme_db == nil {
		return fallback
	}
	type_return: cstring = nil
	v: xlib.XrmValue
	if xlib.XrmGetResource(theme_db, cstr(key), "*", &type_return, &v) == false ||
	    v.addr == nil || v.size == 0 {
		return fallback
	}
	n := min(int(v.size), 255)
	p := cast([^]u8)v.addr
	buf: [256]u8
	for i in 0..<n do buf[i] = p[i]
	// `buf` is frame-local, so hand back a copy. The caller uses these names
	// only during startup (font/color allocation).
	return strings.clone(string(buf[:n]), context.temp_allocator) or_else fallback
}

// $HOME is the browsing root, so Backspace at home is a no-op rather than
// wandering into /home or /.
within_home :: proc(path: string) -> bool {
	home := app.home
	if path == home {
		return true
	}
	if len(path) <= len(home) {
		return false
	}
	if path[:len(home)] != home {
		return false
	}
	return path[len(home)] == '/'
}

change_dir :: proc(path: string) {
	// `path` may point into the arena we are about to release (parent_path does
	// exactly that), so copy it to frame-local storage first.
	path_copy := strings.clone(path, context.temp_allocator) or_else path
	if !within_home(path_copy) {
		app.status = "stops at $HOME"
		return
	}

	mem.arena_free_all(&app.dir_arena)
	app.dir_alloc = mem.arena_allocator(&app.dir_arena)
	app.selected = make(map[string]bool, 16, app.dir_alloc)

	entries, err := load_directory(path_copy, app.dir_alloc)
	if err != nil {
		app.status = "cannot open directory"
		app.cwd = strings.clone(path_copy, app.dir_alloc) or_else path_copy
		app.entries = nil
		app.match_count = 0
		return
	}
	app.cwd = strings.clone(path_copy, app.dir_alloc) or_else path_copy
	app.entries = entries
	app.filter_len = 0
	app.cursor = 0
	app.scroll = 0
	app.status = ""
	rebuild_matches()
}

rebuild_matches :: proc() {
	filter := string(app.filter_buf[:app.filter_len])
	app.match_count = 0
	for e, i in app.entries {
		if !app.show_hidden && is_hidden(e.name) {
			continue
		}
		if !matches_filter(e.name, string(filter)) {
			continue
		}
		if app.match_count < len(app.matches_buf) {
			app.matches_buf[app.match_count] = i
			app.match_count += 1
		}
	}
	if app.cursor >= app.match_count {
		app.cursor = max(0, app.match_count - 1)
	}
	adjust_scroll()
}

visible_rows :: proc() -> int {
	if app.font == nil {
		return 1
	}
	pad := 8
	lineh := int(app.font.height) + 4
	header := 2 * lineh + 2 * pad
	rows := (app.win_h - header - 2 * lineh - pad) / lineh
	return max(1, rows)
}

adjust_scroll :: proc() {
	rows := visible_rows()
	if app.cursor < app.scroll {
		app.scroll = app.cursor
	}
	if app.cursor >= app.scroll + rows {
		app.scroll = app.cursor - rows + 1
	}
}

event_loop :: proc() {
	fds: [2]posix.pollfd
	for app.running {
		fds[0] = posix.pollfd{fd = posix.FD(xlib.ConnectionNumber(app.dpy)), events = {.IN}}
		fds[1] = posix.pollfd{fd = app.ipc_fd, events = {.IN}}
		if posix.poll(&fds[0], 2, -1) < 0 {
			continue
		}
		if .IN in fds[0].revents {
			for xlib.Pending(app.dpy) > 0 {
				ev: xlib.XEvent
				xlib.NextEvent(app.dpy, &ev)
				handle_event(&ev)
				if !app.running {
					break
				}
			}
		}
		if .IN in fds[1].revents && ipc_pending_toggle(app.ipc_fd) {
			toggle_window()
		}
	}
}

handle_event :: proc(ev: ^xlib.XEvent) {
	#partial switch ev.type {
	case .KeyPress:
		handle_key(ev)
	case .Expose:
		if ev.xexpose.count == 0 {
			draw()
		}
	case .MapNotify:
		app.mapped = true
		// cwm has managed and mapped us. Ask it to make the picker current as
		// well, so CM-x closes this window rather than the previous one.
		if !app.activated {
			app.activated = true
			request_activate()
		}
		draw()
	case .UnmapNotify:
		app.mapped = false
	case .ConfigureNotify:
		app.win_w = int(ev.xconfigure.width)
		app.win_h = int(ev.xconfigure.height)
		adjust_scroll()
		draw()
	case .ButtonPress:
		handle_button(ev)
	case .ClientMessage:
		if xlib.Atom(ev.xclient.data.l[0]) == app.close_atom {
			app.running = false
		}
	case:
	}
}

handle_button :: proc(ev: ^xlib.XEvent) {
	if app.font == nil {
		return
	}
	#partial switch ev.xbutton.button {
	case .Button4: // wheel up
		app.cursor = max(0, app.cursor - 3)
		adjust_scroll()
		draw()
	case .Button5: // wheel down
		app.cursor = max(0, min(app.match_count - 1, app.cursor + 3))
		adjust_scroll()
		draw()
	case .Button1:
		pad := 8
		lineh := int(app.font.height) + 4
		header := 2 * lineh + 2 * pad
		y := int(ev.xbutton.y)
		if y < header || app.match_count == 0 {
			return
		}
		row := app.scroll + (y - header) / lineh
		if row >= app.match_count {
			return
		}
		app.cursor = row
		now := ev.xbutton.time
		double := ev.xbutton.time - app.last_click < 400 && row == app.last_row
		app.last_click = now
		app.last_row = row
		if double {
			activate_current()
		}
		draw()
	case:
	}
}

handle_key :: proc(ev: ^xlib.XEvent) {
	buf: [64]u8
	ks := xlib.KeySym(0)
	n := xlib.LookupString(&ev.xkey, &buf[0], c.int(len(buf) - 1), &ks, nil)
	ctrl := .ControlMask in ev.xkey.state

	// Quit and window toggling work from both modes.
	if ctrl && (ks == .XK_q || ks == .XK_c) {
		app.running = false
		return
	}

	if app.mode == .command {
		#partial switch ks {
		case .XK_Return:
			cmd := string(app.cmd_buf[:app.cmd_len])
			app.mode = .list
			app.cmd_len = 0
			if len(strings.trim_space(cmd)) == 0 {
				app.status = ""
				draw()
				return
			}
			paths := chosen_paths()
			if len(paths) > 0 {
				run_command(cmd, paths)
				app.status = "ran action"
			} else {
				app.status = "no selection"
			}
			draw()
			return
		case .XK_Escape:
			app.mode = .list
			app.cmd_len = 0
			app.status = ""
			draw()
			return
		case .XK_BackSpace:
			if app.cmd_len > 0 {
				app.cmd_len -= 1
			}
			draw()
			return
		case:
		}
		for k in 0..<n {
			b := buf[k]
			if b >= 0x20 && b != 0x7f {
				append_byte(app.cmd_buf[:], &app.cmd_len, b)
			}
		}
		draw()
		return
	}

	// Control keys are handled first so plain letters (including j, k, q and
	// space) always fall through to the filter. Type-to-filter must win.
	if ctrl {
		#partial switch ks {
		case .XK_o:
			app.show_hidden = !app.show_hidden
			app.cursor = 0
			rebuild_matches()
		case .XK_slash:
			toggle_window()
		case:
		}
		draw()
		return
	}

	#partial switch ks {
	case .XK_Up:
		app.cursor = max(0, app.cursor - 1)
		adjust_scroll()
	case .XK_Down:
		app.cursor = max(0, min(app.match_count - 1, app.cursor + 1))
		adjust_scroll()
	case .XK_Home:
		app.cursor = 0
		adjust_scroll()
	case .XK_End:
		app.cursor = max(0, app.match_count - 1)
		adjust_scroll()
	case .XK_Prior:
		app.cursor = max(0, app.cursor - visible_rows())
		adjust_scroll()
	case .XK_Next:
		app.cursor = max(0, min(app.match_count - 1, app.cursor + visible_rows()))
		adjust_scroll()
	case .XK_Return:
		activate_current()
	case .XK_Tab:
		toggle_selection()
	case .XK_BackSpace:
		if app.filter_len > 0 {
			app.filter_len -= 1
			app.cursor = 0
			rebuild_matches()
		} else {
			change_dir(parent_path(app.cwd))
		}
	case .XK_Escape:
		if app.filter_len > 0 {
			app.filter_len = 0
			rebuild_matches()
		} else {
			app.running = false
		}
	case .XK_greater:
		app.mode = .command
		app.cmd_len = 0
		app.status = "%f one   %F all   %d directory"
	case:
		added := false
		for k in 0..<n {
			b := buf[k]
			if b >= 0x20 && b != 0x7f {
				append_byte(app.filter_buf[:], &app.filter_len, b)
				added = true
			}
		}
		if added {
			app.cursor = 0
			rebuild_matches()
		}
	}
	draw()
}

activate_current :: proc() {
	if app.match_count == 0 {
		app.status = "nothing here"
		return
	}
	e := app.entries[app.matches_buf[app.cursor]]
	if e.is_dir {
		change_dir(join_path(app.cwd, e.name))
		return
	}
	paths := chosen_paths()
	if len(paths) == 0 {
		return
	}
	if app.exec_cmd != "" {
		run_command(app.exec_cmd, paths)
		app.running = false
		return
	}
	if app.print0 {
		for p in paths {
			_ = posix.write(posix.FD(1), cast([^]byte)cstr(p), c.size_t(len(p)))
			zero: u8 = 0
			_ = posix.write(posix.FD(1), &zero, 1)
		}
	} else {
		for p in paths {
			fmt.println(p)
		}
	}
	app.running = false
}

toggle_selection :: proc() {
	if app.match_count == 0 {
		return
	}
	e := app.entries[app.matches_buf[app.cursor]]
	path := join_path(app.cwd, e.name)
	if app.selected[path] {
		delete_key(&app.selected, path)
	} else {
		// Map keys outlive the frame, so they must not point at temp memory.
		key, key_err := strings.clone(path, app.dir_alloc)
		if key_err == nil {
			app.selected[key] = true
		}
	}
}

show_window :: proc() {
	_ = xlib.MapRaised(app.dpy, app.win)
	app.mapped = true
	xlib.Flush(app.dpy)
}

toggle_window :: proc() {
	if app.mapped {
		// Ask cwm to hide the client. cwm keeps it in its client list and sets
		// CLIENT_HIDDEN, so showing it again does not look like a new window.
		app.mapped = false
		_ = xlib.IconifyWindow(app.dpy, app.win, app.screen)
	} else {
		app.mapped = true
		request_activate()
	}
	xlib.Flush(app.dpy)
}

// Send the EWMH activate request to the root window. cwm handles it with
// client_show(), which maps the window and warps the pointer into it.
request_activate :: proc() {
	ev: xlib.XEvent
	ev.xclient.type = .ClientMessage
	ev.xclient.send_event = true
	ev.xclient.display = app.dpy
	ev.xclient.window = app.win
	ev.xclient.message_type = app.active_atom
	ev.xclient.format = 32
	ev.xclient.data.l[0] = 1 // source indication: a normal application
	ev.xclient.data.l[1] = xlib.CurrentTime
	ev.xclient.data.l[2] = 0
	_ = xlib.SendEvent(
		app.dpy, app.root, false,
		xlib.EventMask{.SubstructureRedirect, .SubstructureNotify}, &ev,
	)
	xlib.Flush(app.dpy)
}

chosen_paths :: proc() -> []string {
	n := 0
	for e in app.entries {
		if n >= len(chosen_buf) {
			break
		}
		path := join_path(app.cwd, e.name)
		if app.selected[path] {
			chosen_buf[n] = path
			n += 1
		}
	}
	if n == 0 && app.match_count > 0 {
		e := app.entries[app.matches_buf[app.cursor]]
		chosen_buf[0] = join_path(app.cwd, e.name)
		n = 1
	}
	return chosen_buf[:n]
}

run_command :: proc(template: string, paths: []string) {
	out: [8192]u8
	lp := 0
	saw_placeholder := false
	i := 0
	for i < len(template) {
		if template[i] == '%' && i + 1 < len(template) {
			next := template[i + 1]
			switch next {
			case 'f':
				if len(paths) > 0 {
					quote_append(out[:], &lp, paths[0])
				}
				saw_placeholder = true
			case 'F':
				for p, j in paths {
					if j > 0 {
						append_byte(out[:], &lp, ' ')
					}
					quote_append(out[:], &lp, p)
				}
				saw_placeholder = true
			case 'd':
				quote_append(out[:], &lp, app.cwd)
				saw_placeholder = true
			case '%':
				append_byte(out[:], &lp, '%')
				saw_placeholder = true
			case:
				append_byte(out[:], &lp, '%')
				append_byte(out[:], &lp, next)
			}
			i += 2
			continue
		}
		append_byte(out[:], &lp, template[i])
		i += 1
	}
	if !saw_placeholder {
		append_byte(out[:], &lp, ' ')
		for p, j in paths {
			if j > 0 {
				append_byte(out[:], &lp, ' ')
			}
			quote_append(out[:], &lp, p)
		}
	}
	out[min(lp, len(out) - 1)] = 0

	pid := posix.fork()
	if pid == 0 {
		// Keep the action from inheriting the picker's X connection or control
		// socket. The parent's descriptors stay open in its own process table.
		posix.close(app.ipc_fd)
		posix.close(posix.FD(xlib.ConnectionNumber(app.dpy)))
		argv := [4]cstring{"sh", "-c", cast(cstring)&out[0], nil}
		posix.execv("/bin/sh", &argv[0])
		posix._exit(127)
	}
}

quote_append :: proc(buf: []u8, lp: ^int, s: string) {
	append_byte(buf, lp, '\'')
	for i in 0..<len(s) {
		c := s[i]
		if c == '\'' {
			append_byte(buf, lp, '\'')
			append_byte(buf, lp, '\\')
			append_byte(buf, lp, '\'')
			append_byte(buf, lp, '\'')
		} else {
			append_byte(buf, lp, c)
		}
	}
	append_byte(buf, lp, '\'')
}

append_byte :: proc(buf: []u8, lp: ^int, b: u8) {
	if lp^ < len(buf) {
		buf[lp^] = b
		lp^ += 1
	}
}

draw :: proc() {
	free_all(context.temp_allocator)
	xlib.ClearWindow(app.dpy, app.win)
	if app.xft == nil || app.font == nil {
		xlib.Flush(app.dpy)
		return
	}

	pad := 8
	lineh := int(app.font.height) + 4
	baseline := pad + int(app.font.ascent)
	header := 2 * lineh + 2 * pad

	draw_text(pad, baseline, app.cwd, &app.accent)
	filter := string(app.filter_buf[:app.filter_len])
	prompt := "filter: "
	entry_text := filter
	if app.mode == .command {
		prompt = "action: "
		entry_text = string(app.cmd_buf[:app.cmd_len])
	}
	prompt_x := pad + text_width(prompt)
	draw_text(pad, baseline + lineh, prompt, &app.dim)
	draw_text(prompt_x, baseline + lineh, entry_text, &app.fg)
	if app.status != "" {
		status_x := prompt_x + text_width(entry_text) + 2 * pad
		draw_text(status_x, baseline + lineh, app.status, &app.dim)
	}

	rows := visible_rows()
	marker_w := text_width(">> ")
	for row in 0..<rows {
		idx := app.scroll + row
		if idx >= app.match_count {
			break
		}
		e := app.entries[app.matches_buf[idx]]
		y := header + row * lineh
		base := y + int(app.font.ascent)
		if idx == app.cursor {
			DrawRect(app.xft, &app.sel_bg, 0, c.int(y), c.uint(app.win_w), c.uint(lineh))
		}
		col := &app.fg
		if e.is_dir {
			col = &app.accent
		}
		if idx == app.cursor {
			col = &app.sel_fg
		}
		marker := "  "
		if app.selected[join_path(app.cwd, e.name)] {
			marker = "* "
		}
		if idx == app.cursor {
			marker = ">> "
		}
		draw_text(pad, base, marker, &app.dim)
		draw_text(pad + marker_w, base, e.name, col)
		if e.is_dir {
			draw_text(pad + marker_w + text_width(e.name), base, "/", col)
		}
	}

	footer1_y := app.win_h - 2 * lineh + int(app.font.ascent) - 2
	footer2_y := app.win_h - lineh + int(app.font.ascent) - 2
	draw_text(pad, footer1_y, "Type filter   Up/Down move   PgUp/PgDn screen   Tab mark   Enter choose", &app.dim)
	draw_text(pad, footer2_y, "Backspace edit/up   Home/End jump   > action   Ctrl+O hidden   Esc/Ctrl+Q quit", &app.dim)
	xlib.Flush(app.dpy)
}

draw_text :: proc(x, y: int, s: string, color: ^Xft_Color) {
	if app.font == nil || len(s) == 0 {
		return
	}
	shown := fit_text(s, app.win_w - 2 * 8 - x)
	if len(shown) == 0 {
		return
	}
	DrawStringUtf8(app.xft, color, app.font, c.int(x), c.int(y), cstr(shown), c.int(len(shown)))
}

text_width :: proc(s: string) -> int {
	if app.font == nil || len(s) == 0 {
		return 0
	}
	info: Xft_Glyph_Info
	TextExtentsUtf8(app.dpy, app.font, cstr(s), c.int(len(s)), &info)
	return int(info.width)
}

fit_text :: proc(s: string, max_w: int) -> string {
	if text_width(s) <= max_w {
		return s
	}
	for n := len(s) - 1; n > 0; n -= 1 {
		if text_width(s[:n]) <= max_w {
			return s[:n]
		}
	}
	return ""
}
