/*
 * obhud - tiny always-on-top audio readout for X11.
 *
 * Reads newline-terminated frames from stdin. A blank line ends a frame.
 * With -t N, the window hides N milliseconds after the last update; -t 0
 * keeps it visible until the process exits. Font and colors come from the
 * shared xmenu.* X resources, so the HUD matches the menus.
 */
#include <errno.h>
#include <locale.h>
#include <poll.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/Xresource.h>
#include <X11/Xft/Xft.h>

/*
 * Two lines: the audio readout and an optional launch notice such as
 * "Opening Firefox". A blank line ends the frame.
 */
#define MAX_LINES 2
#define LINE_LEN 256
#define RES_LEN 256

static Display *dpy;
static XrmDatabase xdb;
static Window win;
static Visual *visual;
static Colormap cmap;
static XftFont *font;
static XftColor fg;
static unsigned long bgpixel;
static int screen;
static int lineh = 20;
static int winw = 420;
static int winh = 32;

static char lines[MAX_LINES][LINE_LEN];
static int nlines;
static char shown[MAX_LINES][LINE_LEN];
static int nshown;
static int mapped;
static long long lastupdate_ms;
static int timeout_ms = 0;

static void place(void);
static void draw(void);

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

static void
init_x(void)
{
	XSetWindowAttributes wa;
	const char *fontname;
	const char *fgname;
	const char *bgname;
	char *resources;
	static char fontbuf[RES_LEN];
	static char fgbuf[64];
	static char bgbuf[64];
	XftColor bgcolor;

	setlocale(LC_ALL, "");

	dpy = XOpenDisplay(NULL);
	if (dpy == NULL) {
		fprintf(stderr, "obhud: cannot open display\n");
		exit(1);
	}
	resources = XResourceManagerString(dpy);
	if (resources != NULL)
		xdb = XrmGetStringDatabase(resources);
	screen = DefaultScreen(dpy);
	visual = DefaultVisual(dpy, screen);
	cmap = DefaultColormap(dpy, screen);

	/* One theme source: xmenu.* in ~/.Xresources. */
	fontname = resource_or("xmenu.font", "IBMPlexMono:pixelsize=16:antialias=true",
	    fontbuf, sizeof(fontbuf));
	fgname = resource_or("xmenu.foreground", "#f4f4f4", fgbuf, sizeof(fgbuf));
	bgname = resource_or("xmenu.background", "#161616", bgbuf, sizeof(bgbuf));

	font = XftFontOpenName(dpy, screen, fontname);
	if (font == NULL) {
		fprintf(stderr, "obhud: cannot load font %s\n", fontname);
		exit(1);
	}
	if (!XftColorAllocName(dpy, visual, cmap, fgname, &fg) ||
	    !XftColorAllocName(dpy, visual, cmap, bgname, &bgcolor)) {
		fprintf(stderr, "obhud: cannot allocate colors\n");
		exit(1);
	}
	bgpixel = bgcolor.pixel;
	lineh = font->height + 4;

	memset(&wa, 0, sizeof(wa));
	wa.override_redirect = True;
	wa.background_pixel = bgpixel;
	wa.event_mask = ExposureMask | StructureNotifyMask;

	win = XCreateWindow(dpy, RootWindow(dpy, screen),
	    0, 0, winw, winh, 0, DefaultDepth(dpy, screen), InputOutput,
	    visual, CWOverrideRedirect | CWBackPixel | CWEventMask,
	    &wa);
	XStoreName(dpy, win, "obdesk audio");
	place();
}

static void
place(void)
{
	XWindowAttributes rootattr;
	const char *pos;
	int x;

	XGetWindowAttributes(dpy, RootWindow(dpy, screen), &rootattr);
	pos = getenv("OBDESK_HUD_POS");
	if (pos != NULL && strcmp(pos, "top-left") == 0)
		x = 0;
	else
		x = rootattr.width - winw;
	if (x < 0)
		x = 0;

	XMoveWindow(dpy, win, x, 0);
	XRaiseWindow(dpy, win);
}

static int
text_width(const char *s)
{
	XGlyphInfo ext;

	XftTextExtents8(dpy, font, (const XftChar8 *)s, (int)strlen(s), &ext);
	return (int)ext.width;
}

static void
draw(void)
{
	XftDraw *draw;
	int i;
	const int pad = 8;
	int width = 1;
	int height;

	if (nshown == 0)
		return;

	for (i = 0; i < nshown; i++) {
		int w = text_width(shown[i]) + 2 * pad;
		if (w > width)
			width = w;
	}
	height = 2 * pad + nshown * lineh;
	if (winw != width || winh != height) {
		winw = width;
		winh = height;
		XResizeWindow(dpy, win, winw, winh);
		place();
	}
	XClearWindow(dpy, win);

	draw = XftDrawCreate(dpy, win, visual, cmap);
	if (draw == NULL)
		return;
	for (i = 0; i < nshown; i++) {
		XftDrawString8(draw, &fg, font, pad,
		    pad + font->ascent + i * lineh,
		    (const XftChar8 *)shown[i], (int)strlen(shown[i]));
	}
	XftDrawDestroy(draw);
	XFlush(dpy);
}

static void
show_frame(void)
{
	int i;

	if (nlines == 0)
		return;
	nshown = nlines;
	for (i = 0; i < nshown; i++)
		snprintf(shown[i], sizeof(shown[i]), "%s", lines[i]);
	if (!mapped) {
		XMapWindow(dpy, win);
		XRaiseWindow(dpy, win);
		mapped = 1;
	}
	draw();
	lastupdate_ms = now_ms();
}

static void
hide(void)
{
	if (!mapped)
		return;
	XUnmapWindow(dpy, win);
	XFlush(dpy);
	mapped = 0;
}

int
main(int argc, char **argv)
{
	struct pollfd fds[2];
	char buf[8192];
	size_t used = 0;
	int ch;

	while ((ch = getopt(argc, argv, "t:")) != -1) {
		switch (ch) {
		case 't':
			timeout_ms = atoi(optarg);
			if (timeout_ms < 0)
				timeout_ms = 0;
			break;
		default:
			fprintf(stderr, "usage: obhud [-t milliseconds]\n");
			return 1;
		}
	}

	init_x();

	fds[0].fd = STDIN_FILENO;
	fds[0].events = POLLIN;
	fds[1].fd = ConnectionNumber(dpy);
	fds[1].events = POLLIN;

	for (;;) {
		int timeout = -1;
		if (mapped && timeout_ms > 0) {
			long long elapsed = now_ms() - lastupdate_ms;
			timeout = elapsed < timeout_ms ? 100 : 0;
		}
		int ready = poll(fds, 2, timeout);
		char *p;
		char *e;

		if (ready < 0) {
			if (errno == EINTR)
				continue;
			break;
		}

		if (fds[0].revents & (POLLIN | POLLHUP)) {
			ssize_t n = read(STDIN_FILENO, buf + used, sizeof(buf) - used - 1);
			if (n <= 0)
				break;
			used += (size_t)n;
			buf[used] = '\0';

			p = buf;
			while ((e = strchr(p, '\n')) != NULL) {
				*e = '\0';
				if (*p == '\0') {
					show_frame();
					nlines = 0;
				} else if (nlines < MAX_LINES) {
					snprintf(lines[nlines], sizeof(lines[0]), "%s", p);
					nlines++;
				}
				p = e + 1;
			}
			used = strlen(p);
			if (used > 0)
				memmove(buf, p, used);
			buf[used] = '\0';
		}

		if (fds[1].revents & POLLIN) {
			XEvent ev;
			while (XPending(dpy) > 0) {
				XNextEvent(dpy, &ev);
				if (ev.type == Expose && mapped)
					draw();
			}
		}

		if (mapped && timeout_ms > 0 &&
		    now_ms() - lastupdate_ms >= timeout_ms)
			hide();
	}

	hide();
	XDestroyWindow(dpy, win);
	if (xdb != NULL)
		XrmDestroyDatabase(xdb);
	XCloseDisplay(dpy);
	return 0;
}
