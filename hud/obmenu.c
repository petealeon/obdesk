/*
 * obmenu - small native menu for obdesk.
 *
 * It reads an xmenu-style specification from stdin: one row per line, with
 * the label and action separated by a tab. An action of ":" (or an empty
 * action) marks a visible but non-selectable row, such as a heading.
 * Selecting a row prints its action to stdout and exits 0; Escape closes the
 * menu without output and exits 1.
 *
 * Compared with xmenu, the numbered rows (labels such as "1. Internal Audio")
 * select immediately when you press 1..9. Font and colors come from the same
 * xmenu.* X resources as obhud, so the overlay keeps the shared theme.
 */
#include <errno.h>
#include <locale.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <time.h>
#include <unistd.h>

#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/Xresource.h>
#include <X11/Xft/Xft.h>
#include <X11/extensions/Xrandr.h>

#define RES_LEN 256
#define PAD_X 12
#define OUTER_PAD_Y 4
#define MARGIN 10
#define MIN_WIDTH 260
#define SEARCH_TIMEOUT_MS 800

struct row {
	char *label;
	char *action;
	int selectable;
	int height;
};

static Display *dpy;
static XrmDatabase xdb;
static Window win;
static Visual *visual;
static Colormap cmap;
static XftFont *font;
static XftColor fg;
static XftColor bg;
static XftColor selfg;
static XftColor selbg;
static int screen;
static int borderw = 1;
static int row_h;
static int outer_pad_y = OUTER_PAD_Y;
static int max_list_h;
static int winw;
static int winh;
static int mon_x;
static int mon_y;
static int mon_w;
static int mon_h;

static struct row *rows;
static int nrows;
static int sel = -1;
static int top;

static char search[64];
static int search_len;
static long long search_at;

static long long
now_ms(void)
{
	struct timespec ts;

	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (long long)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

static const char *
resource_or(const char *key, const char *def, char *buf, size_t n)
{
	XrmValue val;
	char *type;

	if (xdb != NULL && XrmGetResource(xdb, key, "*", &type, &val) == True &&
	    val.addr != NULL && val.size > 0) {
		snprintf(buf, n, "%.*s", (int)val.size, (char *)val.addr);
		return buf;
	}
	return def;
}

static int
resource_int(const char *key, int def)
{
	char buf[64];
	XrmValue val;
	char *type;

	if (xdb != NULL && XrmGetResource(xdb, key, "*", &type, &val) == True &&
	    val.addr != NULL && val.size > 0) {
		snprintf(buf, sizeof(buf), "%.*s", (int)val.size,
		    (char *)val.addr);
		return atoi(buf);
	}
	return def;
}

static void
add_row(const char *label, const char *action)
{
	struct row *r;

	rows = realloc(rows, (size_t)(nrows + 1) * sizeof(*rows));
	if (rows == NULL) {
		fprintf(stderr, "obmenu: out of memory\n");
		exit(1);
	}
	r = &rows[nrows++];
	r->label = strdup(label != NULL ? label : "");
	r->action = strdup(action != NULL ? action : "");
	if (r->label == NULL || r->action == NULL) {
		fprintf(stderr, "obmenu: out of memory\n");
		exit(1);
	}
	r->selectable = r->action[0] != '\0' && strcmp(r->action, ":") != 0;
	r->height = 0;
}

static void
read_spec(void)
{
	char *line = NULL;
	size_t cap = 0;
	ssize_t len;

	while ((len = getline(&line, &cap, stdin)) != -1) {
		char *tab;

		while (len > 0 && (line[len - 1] == '\n' ||
		    line[len - 1] == '\r'))
			line[--len] = '\0';
		tab = strchr(line, '\t');
		if (tab != NULL) {
			*tab = '\0';
			add_row(line, tab + 1);
		} else {
			add_row(line, "");
		}
	}
	free(line);
}

static int
height_range(int from, int to)
{
	int h = 0;
	int i;

	for (i = from; i < to && i < nrows; i++)
		h += rows[i].height;
	return h;
}

static int
visible_end(int from)
{
	int h = 0;
	int i;

	for (i = from; i < nrows; i++) {
		if (h + rows[i].height > max_list_h)
			break;
		h += rows[i].height;
	}
	return i;
}

static void
adjust_view(void)
{
	if (sel < 0)
		return;
	if (top > nrows - 1)
		top = nrows - 1;
	if (top < 0)
		top = 0;
	if (sel < top)
		top = sel;
	while (top < sel && height_range(top, sel + 1) > max_list_h)
		top++;
	if (top > sel)
		top = sel;
}

static void
compute_layout(void)
{
	int width = MIN_WIDTH;
	int height;
	int end;
	int i;

	for (i = 0; i < nrows; i++) {
		int w;

		if (rows[i].label[0] == '\0')
			continue;
		{
			XGlyphInfo ext;
			XftTextExtentsUtf8(dpy, font,
			    (const FcChar8 *)rows[i].label,
			    (int)strlen(rows[i].label), &ext);
			w = (int)ext.width + 2 * PAD_X + 2 * borderw;
		}
		if (w > width)
			width = w;
	}
	{
		int maxw = mon_w - 2 * MARGIN;
		if (maxw < 1)
			maxw = 1;
		if (width > maxw)
			width = maxw;
		if (width < MIN_WIDTH && MIN_WIDTH <= maxw)
			width = MIN_WIDTH;
	}

	adjust_view();
	end = visible_end(top);
	height = height_range(top, end) + 2 * outer_pad_y + 2 * borderw;
	if (height > mon_h - 2 * MARGIN)
		height = mon_h - 2 * MARGIN;
	if (height < row_h + 2 * outer_pad_y + 2 * borderw)
		height = row_h + 2 * outer_pad_y + 2 * borderw;

	winw = width;
	winh = height;
}

static void
draw(void)
{
	XftDraw *xd;
	int y;
	int end;
	int i;

	compute_layout();
	XResizeWindow(dpy, win, (unsigned int)winw, (unsigned int)winh);
	XClearWindow(dpy, win);

	xd = XftDrawCreate(dpy, win, visual, cmap);
	if (xd == NULL)
		return;
	y = borderw + outer_pad_y;
	end = visible_end(top);
	for (i = top; i < end; i++) {
		int rh = rows[i].height;

		if (y + rh > winh - borderw - outer_pad_y)
			break;
		if (i == sel && rows[i].selectable)
			XftDrawRect(xd, &selbg, borderw, y,
			    (unsigned int)(winw - 2 * borderw),
			    (unsigned int)rh);
		if (rows[i].label[0] != '\0') {
			XftColor *color = i == sel && rows[i].selectable ?
			    &selfg : &fg;
			int baseline = y + (rh - font->height) / 2 +
			    font->ascent;

			XftDrawStringUtf8(xd, color, font,
			    borderw + PAD_X, baseline,
			    (const FcChar8 *)rows[i].label,
			    (int)strlen(rows[i].label));
		}
		y += rh;
	}
	XftDrawDestroy(xd);
	XFlush(dpy);
}

static int
find_monitor(void)
{
	int rx = 0, ry = 0;
	int wx, wy;
	Window root, child;
	unsigned int mask;
	int nmon = 0;
	XRRMonitorInfo *mons;
	XWindowAttributes rootattr;
	int i;
	int best = -1;

	root = DefaultRootWindow(dpy);
	XGetWindowAttributes(dpy, root, &rootattr);
	mon_x = 0;
	mon_y = 0;
	mon_w = rootattr.width;
	mon_h = rootattr.height;

	if (!XQueryPointer(dpy, root, &root, &child, &rx, &ry, &wx, &wy,
	    &mask))
		return 0;

	mons = XRRGetMonitors(dpy, root, True, &nmon);
	if (mons == NULL || nmon <= 0)
		return 0;

	for (i = 0; i < nmon; i++) {
		if (rx >= mons[i].x && rx < mons[i].x + mons[i].width &&
		    ry >= mons[i].y && ry < mons[i].y + mons[i].height) {
			best = i;
			break;
		}
	}
	if (best < 0) {
		int dist = -1;

		for (i = 0; i < nmon; i++) {
			int cx = mons[i].x + mons[i].width / 2;
			int cy = mons[i].y + mons[i].height / 2;
			int d = abs(cx - rx) + abs(cy - ry);
			if (dist < 0 || d < dist) {
				dist = d;
				best = i;
			}
		}
	}
	if (best >= 0) {
		mon_x = mons[best].x;
		mon_y = mons[best].y;
		mon_w = mons[best].width;
		mon_h = mons[best].height;
	}
	XRRFreeMonitors(mons);
	return 0;
}

static void
place_window(const char *pos)
{
	int hx = 1, vy = 1;
	int x, y;

	if (pos != NULL) {
		if (strstr(pos, "left") != NULL)
			hx = 0;
		else if (strstr(pos, "right") != NULL)
			hx = 2;
		if (strstr(pos, "top") != NULL)
			vy = 0;
		else if (strstr(pos, "bottom") != NULL)
			vy = 2;
	}
	if (hx == 0)
		x = mon_x + MARGIN;
	else if (hx == 2)
		x = mon_x + mon_w - winw - MARGIN;
	else
		x = mon_x + (mon_w - winw) / 2;
	if (vy == 0)
		y = mon_y + MARGIN;
	else if (vy == 2)
		y = mon_y + mon_h - winh - MARGIN;
	else
		y = mon_y + (mon_h - winh) / 2;

	if (x < mon_x)
		x = mon_x;
	if (x + winw > mon_x + mon_w)
		x = mon_x + mon_w - winw;
	if (x < mon_x)
		x = mon_x;
	if (y < mon_y)
		y = mon_y;
	if (y + winh > mon_y + mon_h)
		y = mon_y + mon_h - winh;
	if (y < mon_y)
		y = mon_y;

	XMoveWindow(dpy, win, x, y);
}

static void
init_x(const char *title, const char *pos)
{
	XSetWindowAttributes wa;
	const char *fontname;
	const char *fgname;
	const char *bgname;
	const char *selbgname;
	const char *selfgname;
	const char *borderstr;
	char *resources;
	static char fontbuf[RES_LEN];
	static char fgbuf[64];
	static char bgbuf[64];
	static char selbgbuf[64];
	static char selfgbuf[64];
	int border_width;
	int res_height;
	int i;

	setlocale(LC_ALL, "");

	dpy = XOpenDisplay(NULL);
	if (dpy == NULL) {
		fprintf(stderr, "obmenu: cannot open display\n");
		exit(1);
	}
	resources = XResourceManagerString(dpy);
	if (resources != NULL)
		xdb = XrmGetStringDatabase(resources);
	screen = DefaultScreen(dpy);
	visual = DefaultVisual(dpy, screen);
	cmap = DefaultColormap(dpy, screen);

	fontname = resource_or("xmenu.font",
	    "IBMPlexMono:pixelsize=16:antialias=true",
	    fontbuf, sizeof(fontbuf));
	fgname = resource_or("xmenu.foreground", "#f4f4f4", fgbuf,
	    sizeof(fgbuf));
	bgname = resource_or("xmenu.background", "#161616", bgbuf,
	    sizeof(bgbuf));

	font = XftFontOpenName(dpy, screen, fontname);
	if (font == NULL) {
		fprintf(stderr, "obmenu: cannot load font %s\n", fontname);
		exit(1);
	}
	if (!XftColorAllocName(dpy, visual, cmap, fgname, &fg) ||
	    !XftColorAllocName(dpy, visual, cmap, bgname, &bg)) {
		fprintf(stderr, "obmenu: cannot allocate colors\n");
		exit(1);
	}

	/*
	 * The selection colors are optional. Without an explicit selection
	 * resource, invert the foreground and background, which keeps the
	 * highlight readable in both light and dark themes.
	 */
	borderstr = resource_or("xmenu.selbackground", "", selbgbuf,
	    sizeof(selbgbuf));
	if (borderstr[0] != '\0')
		selbgname = borderstr;
	else
		selbgname = fgname;
	borderstr = resource_or("xmenu.selforeground", "", selfgbuf,
	    sizeof(selfgbuf));
	if (borderstr[0] != '\0')
		selfgname = borderstr;
	else
		selfgname = bgname;
	if (!XftColorAllocName(dpy, visual, cmap, selbgname, &selbg) ||
	    !XftColorAllocName(dpy, visual, cmap, selfgname, &selfg)) {
		fprintf(stderr, "obmenu: cannot allocate selection colors\n");
		exit(1);
	}

	row_h = font->height + 8;
	res_height = resource_int("xmenu.height", 0);
	if (res_height > row_h)
		row_h = res_height;
	for (i = 0; i < nrows; i++) {
		if (rows[i].label[0] == '\0')
			rows[i].height = row_h / 2 > 6 ? row_h / 2 : 6;
		else
			rows[i].height = row_h;
	}

	border_width = resource_int("xmenu.borderWidth", 1);
	if (border_width < 0)
		border_width = 0;
	if (border_width > 8)
		border_width = 8;
	borderw = border_width;

	find_monitor();
	max_list_h = mon_h - 2 * MARGIN - 2 * outer_pad_y - 2 * borderw;
	if (max_list_h < row_h)
		max_list_h = row_h;
	compute_layout();

	memset(&wa, 0, sizeof(wa));
	wa.override_redirect = True;
	wa.background_pixel = bg.pixel;
	wa.border_pixel = fg.pixel;
	wa.event_mask = ExposureMask | KeyPressMask | ButtonPressMask |
	    ButtonReleaseMask | PointerMotionMask | StructureNotifyMask;

	win = XCreateWindow(dpy, RootWindow(dpy, screen),
	    0, 0, (unsigned int)winw, (unsigned int)winh,
	    (unsigned int)borderw, DefaultDepth(dpy, screen), InputOutput,
	    visual, CWOverrideRedirect | CWBackPixel | CWBorderPixel |
	    CWEventMask | CWBorderWidth, &wa);
	XStoreName(dpy, win, title);
	place_window(pos);
	XMapRaised(dpy, win);
	XGrabKeyboard(dpy, win, False, CurrentTime, GrabModeAsync,
	    GrabModeAsync);
	XGrabPointer(dpy, win, False,
	    ButtonPressMask | ButtonReleaseMask | PointerMotionMask,
	    GrabModeAsync, GrabModeAsync, None, None, CurrentTime);
	draw();
}

static int
row_at(int wy)
{
	int y = borderw + outer_pad_y;
	int end = visible_end(top);
	int i;

	if (wy < y)
		return -1;
	for (i = top; i < end; i++) {
		if (wy < y + rows[i].height)
			return i;
		y += rows[i].height;
	}
	return -1;
}

static int
next_selectable(int from, int dir)
{
	int i;

	for (i = from + dir; i >= 0 && i < nrows; i += dir) {
		if (rows[i].selectable)
			return i;
	}
	return from;
}

static void
move_sel(int dir)
{
	int next = next_selectable(sel, dir);

	if (next == sel)
		return;
	sel = next;
	draw();
}

static const char *
match_label(const char *s)
{
	while (*s == ' ' || *s == '\t')
		s++;
	if (s[0] == '>' && s[1] == '>') {
		s += 2;
		while (*s == ' ')
			s++;
	}
	return s;
}

static int
find_digit_row(int d)
{
	char digit = (char)('0' + d);
	int i;

	for (i = 0; i < nrows; i++) {
		const char *s;

		if (!rows[i].selectable)
			continue;
		s = rows[i].label;
		while (*s == ' ' || *s == '\t')
			s++;
		if (s[0] == digit && s[1] == '.')
			return i;
	}
	return -1;
}

static void
activate(int idx)
{
	if (idx < 0 || idx >= nrows || !rows[idx].selectable)
		return;
	printf("%s\n", rows[idx].action);
	fflush(stdout);
	XUngrabPointer(dpy, CurrentTime);
	XUngrabKeyboard(dpy, CurrentTime);
	XCloseDisplay(dpy);
	exit(0);
}

static void
cancel(void)
{
	XUngrabPointer(dpy, CurrentTime);
	XUngrabKeyboard(dpy, CurrentTime);
	XCloseDisplay(dpy);
	exit(1);
}

static void
search_apply(void)
{
	int i;

	if (search_len == 0) {
		sel = next_selectable(-1, 1);
		draw();
		return;
	}
	for (i = 0; i < nrows; i++) {
		if (!rows[i].selectable)
			continue;
		if (strncasecmp(match_label(rows[i].label), search,
		    (size_t)search_len) == 0) {
			sel = i;
			adjust_view();
			draw();
			return;
		}
	}
}

static void
handle_key(XKeyEvent *kev)
{
	char buf[32];
	KeySym ks;
	int n;
	int d;
	int next;

	n = XLookupString(kev, buf, sizeof(buf), &ks, NULL);

	switch (ks) {
	case XK_Escape:
		cancel();
		return;
	case XK_Up:
		move_sel(-1);
		return;
	case XK_Down:
		move_sel(1);
		return;
	case XK_Tab:
		if (kev->state & ShiftMask)
			move_sel(-1);
		else
			move_sel(1);
		return;
	case XK_ISO_Left_Tab:
		move_sel(-1);
		return;
	case XK_Home:
		sel = next_selectable(-1, 1);
		top = 0;
		adjust_view();
		draw();
		return;
	case XK_End:
		sel = next_selectable(nrows, -1);
		adjust_view();
		draw();
		return;
	case XK_Page_Up:
		next = sel;
		for (d = 0; d < max_list_h / row_h; d++)
			next = next_selectable(next, -1);
		if (next != sel) {
			sel = next;
			adjust_view();
			draw();
		}
		return;
	case XK_Page_Down:
		next = sel;
		for (d = 0; d < max_list_h / row_h; d++)
			next = next_selectable(next, 1);
		if (next != sel) {
			sel = next;
			adjust_view();
			draw();
		}
		return;
	case XK_Return:
	case XK_KP_Enter:
	case XK_Right:
		activate(sel);
		return;
	case XK_BackSpace:
		if (search_len > 0) {
			search_len--;
			search[search_len] = '\0';
			search_at = now_ms();
			search_apply();
		}
		return;
	default:
		break;
	}

	if (ks >= XK_1 && ks <= XK_9) {
		d = (int)(ks - XK_0);
		next = find_digit_row(d);
		if (next >= 0) {
			sel = next;
			activate(sel);
			return;
		}
		/* Not a numbered device row: ignore in this menu. */
		return;
	}
	if (ks >= XK_KP_1 && ks <= XK_KP_9) {
		d = (int)(ks - XK_KP_0);
		next = find_digit_row(d);
		if (next >= 0) {
			sel = next;
			activate(sel);
			return;
		}
		return;
	}

	if (n == 1 && buf[0] >= 32 && buf[0] < 127) {
		long long now = now_ms();

		if (search_len == 0 || now - search_at > SEARCH_TIMEOUT_MS)
			search_len = 0;
		if (search_len >= (int)sizeof(search) - 1)
			search_len = 0;
		search[search_len++] = buf[0];
		search[search_len] = '\0';
		search_at = now;
		search_apply();
	}
}

static void
handle_button(XButtonEvent *bev)
{
	int idx;

	if (bev->button == Button4 || bev->button == Button5) {
		move_sel(bev->button == Button4 ? -1 : 1);
		return;
	}
	if (bev->button != Button1)
		return;
	if (bev->x < 0 || bev->y < 0 || bev->x >= winw || bev->y >= winh) {
		cancel();
		return;
	}
	idx = row_at(bev->y);
	if (idx >= 0 && rows[idx].selectable) {
		sel = idx;
		activate(sel);
	}
}

int
main(int argc, char **argv)
{
	const char *title = "obmenu";
	const char *pos = NULL;
	XEvent ev;
	int ch;
	int i;

	if (argc > 0 && argv[0] != NULL && argv[0][0] != '\0')
		title = argv[0];

	while ((ch = getopt(argc, argv, "hip:")) != -1) {
		switch (ch) {
		case 'h':
			fprintf(stderr, "usage: obmenu [-i] [-p position]\n");
			return 0;
		case 'i':
			/* Accepted for xmenu compatibility; matching is
			 * already case-insensitive. */
			break;
		case 'p':
			pos = optarg;
			break;
		default:
			fprintf(stderr, "usage: obmenu [-i] [-p position]\n");
			return 1;
		}
	}

	read_spec();
	if (nrows == 0)
		return 1;

	for (i = 0; i < nrows; i++) {
		if (rows[i].selectable) {
			sel = i;
			break;
		}
	}
	if (sel < 0)
		return 1;

	init_x(title, pos);

	for (;;) {
		XNextEvent(dpy, &ev);
		switch (ev.type) {
		case Expose:
			if (ev.xexpose.count == 0)
				draw();
			break;
		case KeyPress:
			handle_key(&ev.xkey);
			break;
		case ButtonPress:
			handle_button(&ev.xbutton);
			break;
		case MotionNotify: {
			int idx = row_at(ev.xmotion.y);
			if (idx >= 0 && rows[idx].selectable && idx != sel) {
				sel = idx;
				draw();
			}
			break;
		}
		case MapNotify:
			draw();
			break;
		default:
			break;
		}
	}
}
