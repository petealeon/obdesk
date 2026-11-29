/*
 * obhud - tiny always-on-top audio readout for X11.
 *
 * Reads newline-terminated frames from stdin. A blank line ends a frame.
 * The window hides itself after a few seconds of no updates.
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
#include <X11/Xft/Xft.h>

#define MAX_LINES 32
#define LINE_LEN 256

static Display *dpy;
static Window win;
static Visual *visual;
static Colormap cmap;
static XftFont *font;
static XftColor fg;
static XftColor accent;
static unsigned long bgpixel;
static int screen;
static int lineh = 20;
static int winw = 420;
static int winh = 80;

static char lines[MAX_LINES][LINE_LEN];
static int nlines;
static char shown[MAX_LINES][LINE_LEN];
static int nshown;
static int mapped;
static time_t lastupdate;

static void place(void);
static void draw(void);

static const char *
env_or(const char *key, const char *def)
{
	const char *v = getenv(key);

	return (v != NULL && *v != '\0') ? v : def;
}

static void
init_x(void)
{
	XSetWindowAttributes wa;
	const char *fontname;
	const char *fgname;
	const char *accentname;
	const char *bgname;
	XftColor bgcolor;

	setlocale(LC_ALL, "");

	dpy = XOpenDisplay(NULL);
	if (dpy == NULL) {
		fprintf(stderr, "obhud: cannot open display\n");
		exit(1);
	}
	screen = DefaultScreen(dpy);
	visual = DefaultVisual(dpy, screen);
	cmap = DefaultColormap(dpy, screen);

	fontname = env_or("OBDESK_FONT", "monospace:pixelsize=14:antialias=true");
	fgname = env_or("OBDESK_FG", "#f4f4f4");
	accentname = env_or("OBDESK_ACCENT", "#b22222");
	bgname = env_or("OBDESK_BG", "#161616");

	font = XftFontOpenName(dpy, screen, fontname);
	if (font == NULL) {
		fprintf(stderr, "obhud: cannot load font %s\n", fontname);
		exit(1);
	}
	if (!XftColorAllocName(dpy, visual, cmap, fgname, &fg) ||
	    !XftColorAllocName(dpy, visual, cmap, accentname, &accent) ||
	    !XftColorAllocName(dpy, visual, cmap, bgname, &bgcolor)) {
		fprintf(stderr, "obhud: cannot allocate colors\n");
		exit(1);
	}
	bgpixel = bgcolor.pixel;
	lineh = font->height + 6;

	memset(&wa, 0, sizeof(wa));
	wa.override_redirect = True;
	wa.background_pixel = bgpixel;
	wa.border_pixel = accent.pixel;
	wa.event_mask = ExposureMask | StructureNotifyMask;

	win = XCreateWindow(dpy, RootWindow(dpy, screen),
	    0, 0, winw, winh, 1, DefaultDepth(dpy, screen), InputOutput,
	    visual, CWOverrideRedirect | CWBackPixel | CWBorderPixel | CWEventMask,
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
	int y = 24;
	int margin = 24;

	XGetWindowAttributes(dpy, RootWindow(dpy, screen), &rootattr);
	pos = getenv("OBDESK_HUD_POS");
	if (pos != NULL && strcmp(pos, "top-left") == 0)
		x = margin;
	else
		x = rootattr.width - winw - margin;
	if (x < margin)
		x = margin;

	XMoveWindow(dpy, win, x, y);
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
	int width = 160;
	int height;

	if (nshown == 0)
		return;

	for (i = 0; i < nshown; i++) {
		int w = text_width(shown[i]) + 28;
		if (w > width)
			width = w;
	}
	height = 14 + nshown * lineh;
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
		XftDrawString8(draw, i == 0 ? &accent : &fg, font,
		    14, 12 + i * lineh,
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
	lastupdate = time(NULL);
}

static void
hide(void)
{
	if (!mapped)
		return;
	XUnmapWindow(dpy, win);
	mapped = 0;
}

int
main(void)
{
	struct pollfd fds[2];
	char buf[8192];
	size_t used = 0;

	init_x();

	fds[0].fd = STDIN_FILENO;
	fds[0].events = POLLIN;
	fds[1].fd = ConnectionNumber(dpy);
	fds[1].events = POLLIN;

	for (;;) {
		int timeout = mapped ? 500 : -1;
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

		if (mapped && difftime(time(NULL), lastupdate) >= 6)
			hide();
	}

	hide();
	XDestroyWindow(dpy, win);
	XCloseDisplay(dpy);
	return 0;
}
