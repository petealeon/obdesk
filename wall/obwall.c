/*
 * obwall - full-screen wallpaper chooser for cwm on OpenBSD.
 *
 * Scans a wallpaper directory and shows a scrolling 3x3 grid of 16:9
 * thumbnails. Thumbnails are cached under $XDG_CACHE_HOME/obwall so later
 * opens are immediate. Enter applies the selected image with feh and records
 * it in ~/.local/state so the login session can restore it.
 *
 * The window is override-redirect and covers the monitor under the pointer.
 * It is a short-lived program: no daemon, no window-manager integration.
 */
#define _POSIX_C_SOURCE 200809L

#include <sys/stat.h>
#include <sys/types.h>
#include <sys/wait.h>

#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <locale.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <time.h>
#include <unistd.h>

#include <X11/Xlib.h>
#include <X11/Xresource.h>
#include <X11/Xutil.h>
#include <X11/Xft/Xft.h>
#include <X11/extensions/Xrandr.h>
#include <X11/keysym.h>

#include <Imlib2.h>

#define COLS		3
#define ROWS		3
#define MAX_ITEMS	4096
#define PATH_LEN	4096
#define DIR_LEN		(PATH_LEN - 256)
#define NAME_LEN	512
#define CACHE_LEN	PATH_LEN
#define RES_LEN		256

#define THUMB_W		640
#define THUMB_H		360

#define MARGIN		24
#define PAD		20
#define GAP		14
#define SCROLL_W	4
#define SCROLL_GAP	14

/*
 * Scaled thumbnails are kept as X pixmaps so navigation is a blit instead of
 * an Imlib2 rescale. A little more than one screenful keeps scrolling cheap.
 */
#define TILE_CACHE_MAX	12

struct item {
	char	path[PATH_LEN];
	char	name[NAME_LEN];
	char	thumb[CACHE_LEN];
	long long mtime;
	long long size;
	int	failed;
	int	thumb_ready;
};

struct tile_entry {
	int		index;
	int		w;
	int		h;
	Pixmap		pix;
	unsigned long	stamp;
};

static Display	*dpy;
static int	 screen;
static Window	 root;
static Window	 win;
static Visual	*visual;
static Colormap	 cmap;
static int	 depth;
static GC	 gc;
static Pixmap	 pixmap;
static int	 pixmap_w;
static int	 pixmap_h;
static XftFont	*font;
static XftDraw	*xftdraw;
static Drawable	 xft_drawable;
static XftColor	 fg;
static XftColor	 dim;
static XftColor	 accent;
static XftColor	 bg;
static XftColor	 tilebg;
static XrmDatabase xdb;

static int	 winw;
static int	 winh;
static int	 monx;
static int	 mony;

static struct item items[MAX_ITEMS];
static int	 nitems;
static int	 selected;
static int	 top_row;
static int	 quit;
static int	 preparing;

static char	 wall_dir[DIR_LEN];
static char	 state_dir[DIR_LEN];
static char	 cache_dir[DIR_LEN];
static char	 state_idx[PATH_LEN];
static char	 state_path[PATH_LEN];
static char	 current_path[PATH_LEN];

static char	 status_text[PATH_LEN];
static int	 status_error;

static long long last_click_ms;
static int	 last_click_item = -1;

static int	 tile_w;
static int	 tile_h;
static int	 grid_x;
static int	 grid_y;

static struct tile_entry tile_cache[TILE_CACHE_MAX];
static unsigned long tile_stamp;
static int	 dirty;

static void draw(void);
static void pump_events(void);
static void ensure_visible_thumbs(int show_progress);
static void dispatch_event(XEvent *ev);

static long long
now_ms(void)
{
	struct timespec ts;

	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (long long)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

static int
copy_string(char *dst, size_t n, const char *src)
{
	size_t len;

	if (n == 0)
		return -1;
	len = strlen(src);
	if (len >= n) {
		memcpy(dst, src, n - 1);
		dst[n - 1] = '\0';
		return -1;
	}
	memcpy(dst, src, len + 1);
	return 0;
}

static void
path_join(char *dst, size_t n, const char *a, const char *b)
{
	size_t len;

	if (a[0] == '\0') {
		snprintf(dst, n, "%s", b);
		return;
	}
	len = strlen(a);
	if (len > 0 && a[len - 1] == '/')
		snprintf(dst, n, "%s%s", a, b);
	else
		snprintf(dst, n, "%s/%s", a, b);
}

static int
mkdir_p(const char *path, mode_t mode)
{
	char tmp[PATH_LEN];
	size_t len;
	char *p;

	if (path == NULL || path[0] == '\0')
		return -1;
	if (copy_string(tmp, sizeof(tmp), path) != 0)
		return -1;
	len = strlen(tmp);
	if (len > 1 && tmp[len - 1] == '/')
		tmp[len - 1] = '\0';
	for (p = tmp + 1; *p != '\0'; p++) {
		if (*p != '/')
			continue;
		*p = '\0';
		if (mkdir(tmp, mode) != 0 && errno != EEXIST)
			return -1;
		*p = '/';
	}
	if (mkdir(tmp, mode) != 0 && errno != EEXIST)
		return -1;
	return 0;
}

static void
init_paths(const char *dirarg)
{
	const char *home;
	const char *xdg;
	char first[PATH_LEN];

	home = getenv("HOME");
	if (home == NULL || home[0] == '\0')
		home = "/";

	if (dirarg != NULL && dirarg[0] != '\0') {
		copy_string(wall_dir, sizeof(wall_dir), dirarg);
	} else if ((xdg = getenv("OBWALL_DIR")) != NULL && xdg[0] != '\0') {
		copy_string(wall_dir, sizeof(wall_dir), xdg);
	} else {
		snprintf(first, sizeof(first), "%s/Pictures/Wallpaper", home);
		if (access(first, R_OK) == 0)
			copy_string(wall_dir, sizeof(wall_dir), first);
		else
			snprintf(wall_dir, sizeof(wall_dir),
			    "%s/Pictures/Wallpapers", home);
	}

	xdg = getenv("XDG_STATE_HOME");
	if (xdg != NULL && xdg[0] != '\0')
		copy_string(state_dir, sizeof(state_dir), xdg);
	else
		snprintf(state_dir, sizeof(state_dir), "%s/.local/state", home);

	xdg = getenv("XDG_CACHE_HOME");
	if (xdg != NULL && xdg[0] != '\0')
		snprintf(cache_dir, sizeof(cache_dir), "%s/obwall", xdg);
	else
		snprintf(cache_dir, sizeof(cache_dir), "%s/.cache/obwall", home);

	snprintf(state_idx, sizeof(state_idx), "%s/cwm_wallpaper_idx",
	    state_dir);
	snprintf(state_path, sizeof(state_path), "%s/cwm_wallpaper",
	    state_dir);

	mkdir_p(state_dir, 0700);
	mkdir_p(cache_dir, 0700);
}

static int
is_image(const char *name)
{
	const char *dot;

	dot = strrchr(name, '.');
	if (dot == NULL || dot == name)
		return 0;
	return strcasecmp(dot, ".jpg") == 0 ||
	    strcasecmp(dot, ".jpeg") == 0 ||
	    strcasecmp(dot, ".png") == 0 ||
	    strcasecmp(dot, ".webp") == 0 ||
	    strcasecmp(dot, ".avif") == 0 ||
	    strcasecmp(dot, ".heic") == 0 ||
	    strcasecmp(dot, ".heif") == 0 ||
	    strcasecmp(dot, ".jxl") == 0;
}

static uint64_t
fnv1a(const char *s, uint64_t h)
{
	const unsigned char *p;

	p = (const unsigned char *)s;
	while (*p != '\0') {
		h ^= *p++;
		h *= 1099511628211ULL;
	}
	return h;
}

static void
cache_name(struct item *it)
{
	char key[PATH_LEN + 128];
	uint64_t h;

	snprintf(key, sizeof(key), "%s|%lld|%lld|%dx%d",
	    it->path, it->mtime, it->size, THUMB_W, THUMB_H);
	h = fnv1a(key, 1469598103934665603ULL);
	snprintf(it->thumb, sizeof(it->thumb), "%s/%016llx.png",
	    cache_dir, (unsigned long long)h);
}

static int
cmp_items(const void *a, const void *b)
{
	const struct item *ia = a;
	const struct item *ib = b;

	return strcmp(ia->path, ib->path);
}

static int
scan(void)
{
	DIR *d;
	struct dirent *de;
	struct stat st;
	struct item *it;
	char path[PATH_LEN];

	nitems = 0;
	d = opendir(wall_dir);
	if (d == NULL)
		return -1;
	while ((de = readdir(d)) != NULL) {
		if (de->d_name[0] == '.')
			continue;
		if (!is_image(de->d_name))
			continue;
		if (nitems >= MAX_ITEMS) {
			fprintf(stderr, "obwall: too many wallpapers, "
			    "stopping at %d\n", MAX_ITEMS);
			break;
		}
		path_join(path, sizeof(path), wall_dir, de->d_name);
		if (stat(path, &st) != 0 || !S_ISREG(st.st_mode))
			continue;
		it = &items[nitems];
		copy_string(it->path, sizeof(it->path), path);
		copy_string(it->name, sizeof(it->name), de->d_name);
		it->mtime = (long long)st.st_mtime;
		it->size = (long long)st.st_size;
		it->failed = 0;
		cache_name(it);
		it->thumb_ready = (access(it->thumb, R_OK) == 0);
		nitems++;
	}
	closedir(d);
	qsort(items, (size_t)nitems, sizeof(items[0]), cmp_items);
	return 0;
}

/*
 * Make a 16:9 centre-cropped thumbnail. The cache key already includes the
 * source path, mtime, size, and thumbnail dimensions, so a stale file is
 * never reused after the image changes.
 */
static int
make_thumb(struct item *it)
{
	Imlib_Image img;
	Imlib_Image th;
	char tmp[CACHE_LEN + 64];
	int iw;
	int ih;
	int cw;
	int ch;
	int cx;
	int cy;
	int err;

	if (it->failed)
		return -1;
	if (access(it->thumb, R_OK) == 0)
		return 0;

	img = imlib_load_image(it->path);
	if (img == NULL) {
		it->failed = 1;
		return -1;
	}
	imlib_context_set_image(img);
	iw = imlib_image_get_width();
	ih = imlib_image_get_height();
	if (iw <= 0 || ih <= 0) {
		imlib_free_image_and_decache();
		it->failed = 1;
		return -1;
	}

	if ((long long)iw * THUMB_H > (long long)ih * THUMB_W) {
		ch = ih;
		cw = (int)((long long)ih * THUMB_W / THUMB_H);
		cx = (iw - cw) / 2;
		cy = 0;
	} else {
		cw = iw;
		ch = (int)((long long)iw * THUMB_H / THUMB_W);
		cx = 0;
		cy = (ih - ch) / 2;
	}
	if (cw < 1)
		cw = 1;
	if (ch < 1)
		ch = 1;

	th = imlib_create_cropped_scaled_image(cx, cy, cw, ch,
	    THUMB_W, THUMB_H);
	imlib_context_set_image(img);
	imlib_free_image_and_decache();
	if (th == NULL) {
		it->failed = 1;
		return -1;
	}

	imlib_context_set_image(th);
	imlib_image_set_format("png");
	snprintf(tmp, sizeof(tmp), "%s.tmp.%ld", it->thumb, (long)getpid());
	unlink(tmp);
	err = 0;
	imlib_save_image_with_errno_return(tmp, &err);
	imlib_free_image_and_decache();
	if (err != 0 || access(tmp, R_OK) != 0) {
		unlink(tmp);
		it->failed = 1;
		return -1;
	}
	if (rename(tmp, it->thumb) != 0) {
		unlink(tmp);
		it->failed = 1;
		return -1;
	}
	return 0;
}

static void
tile_free(struct tile_entry *t)
{
	if (t->pix != 0) {
		XFreePixmap(dpy, t->pix);
		t->pix = 0;
	}
	t->index = -1;
	t->w = 0;
	t->h = 0;
	t->stamp = 0;
}

static void
tile_clear(void)
{
	int i;

	for (i = 0; i < TILE_CACHE_MAX; i++)
		tile_free(&tile_cache[i]);
}

static struct tile_entry *
tile_lookup(int idx, int w, int h)
{
	int i;

	for (i = 0; i < TILE_CACHE_MAX; i++) {
		if (tile_cache[i].pix != 0 &&
		    tile_cache[i].index == idx &&
		    tile_cache[i].w == w && tile_cache[i].h == h)
			return &tile_cache[i];
	}
	return NULL;
}

static struct tile_entry *
tile_slot(void)
{
	struct tile_entry *best;
	int i;

	best = NULL;
	for (i = 0; i < TILE_CACHE_MAX; i++) {
		if (tile_cache[i].pix == 0)
			return &tile_cache[i];
		if (best == NULL || tile_cache[i].stamp < best->stamp)
			best = &tile_cache[i];
	}
	return best;
}

/*
 * Return a pixmap of the wallpaper at the requested tile size, loading and
 * scaling its cached thumbnail only on a miss. Keeping these around means a
 * selection change is a handful of XCopyArea calls, not nine Imlib2 resizes.
 */
static Pixmap
tile_get(int idx, int w, int h)
{
	struct tile_entry *t;
	struct item *it;
	Imlib_Image img;
	Pixmap p;

	if (idx < 0 || idx >= nitems || w <= 0 || h <= 0)
		return 0;

	t = tile_lookup(idx, w, h);
	if (t != NULL) {
		t->stamp = ++tile_stamp;
		return t->pix;
	}

	it = &items[idx];
	if (!it->thumb_ready)
		return 0;

	img = imlib_load_image(it->thumb);
	if (img == NULL) {
		/* A corrupt cache entry is rebuilt once from the source. */
		unlink(it->thumb);
		it->thumb_ready = 0;
		if (it->failed)
			return 0;
		if (make_thumb(it) != 0) {
			it->failed = 1;
			return 0;
		}
		it->thumb_ready = 1;
		img = imlib_load_image(it->thumb);
		if (img == NULL) {
			it->failed = 1;
			return 0;
		}
	}

	p = XCreatePixmap(dpy, win, (unsigned)w, (unsigned)h, depth);
	if (p == 0) {
		imlib_context_set_image(img);
		imlib_free_image_and_decache();
		return 0;
	}
	XSetForeground(dpy, gc, tilebg.pixel);
	XFillRectangle(dpy, p, gc, 0, 0, (unsigned)w, (unsigned)h);

	imlib_context_set_drawable(p);
	imlib_context_set_image(img);
	imlib_render_image_on_drawable_at_size(0, 0, w, h);
	imlib_free_image_and_decache();

	t = tile_slot();
	tile_free(t);
	t->index = idx;
	t->w = w;
	t->h = h;
	t->pix = p;
	t->stamp = ++tile_stamp;
	return p;
}

static const char *
resource_or(const char *key, const char *def, char *buf, size_t n)
{
	XrmValue val;
	char *type;

	if (xdb != NULL &&
	    XrmGetResource(xdb, key, "*", &type, &val) == True &&
	    val.addr != NULL && val.size > 0) {
		snprintf(buf, n, "%.*s", (int)val.size, (char *)val.addr);
		return buf;
	}
	return def;
}

static int
rect_contains(const XRRMonitorInfo *m, int x, int y)
{
	return x >= m->x && x < m->x + m->width &&
	    y >= m->y && y < m->y + m->height;
}

static void
choose_monitor(int *x, int *y, int *w, int *h)
{
	XRRMonitorInfo *mons;
	XRRMonitorInfo *pick;
	XWindowAttributes attr;
	Window rr;
	Window cr;
	int rx;
	int ry;
	int wx;
	int wy;
	int event_base;
	int error_base;
	int n;
	int i;
	unsigned int mask;

	rx = -1;
	ry = -1;
	if (XQueryPointer(dpy, root, &rr, &cr, &rx, &ry, &wx, &wy,
	    &mask) == False) {
		rx = -1;
		ry = -1;
	}

	if (XRRQueryExtension(dpy, &event_base, &error_base)) {
		n = 0;
		mons = XRRGetMonitors(dpy, root, True, &n);
		if (mons != NULL && n > 0) {
			pick = NULL;
			if (rx >= 0 && ry >= 0) {
				for (i = 0; i < n; i++) {
					if (rect_contains(&mons[i], rx, ry)) {
						pick = &mons[i];
						break;
					}
				}
			}
			if (pick == NULL) {
				for (i = 0; i < n; i++) {
					if (mons[i].primary) {
						pick = &mons[i];
						break;
					}
				}
			}
			if (pick == NULL)
				pick = &mons[0];
			*x = pick->x;
			*y = pick->y;
			*w = pick->width;
			*h = pick->height;
			XRRFreeMonitors(mons);
			if (*w > 0 && *h > 0)
				return;
		} else if (mons != NULL) {
			XRRFreeMonitors(mons);
		}
	}

	if (XGetWindowAttributes(dpy, root, &attr)) {
		*x = 0;
		*y = 0;
		*w = attr.width;
		*h = attr.height;
	} else {
		*x = 0;
		*y = 0;
		*w = DisplayWidth(dpy, screen);
		*h = DisplayHeight(dpy, screen);
	}
}

static void
init_x(void)
{
	XSetWindowAttributes wa;
	XGCValues gcv;
	char *resources;
	char fontbuf[RES_LEN];
	char fgbuf[64];
	char bgbuf[64];
	char accbuf[64];
	char dimbuf[64];
	char tilebuf[64];
	const char *fontname;
	const char *fgname;
	const char *bgname;
	const char *accname;
	const char *dimname;
	const char *tilename;
	int x;
	int y;
	int w;
	int h;

	dpy = XOpenDisplay(NULL);
	if (dpy == NULL) {
		fprintf(stderr, "obwall: cannot open display\n");
		exit(1);
	}
	screen = DefaultScreen(dpy);
	root = RootWindow(dpy, screen);
	visual = DefaultVisual(dpy, screen);
	cmap = DefaultColormap(dpy, screen);
	depth = DefaultDepth(dpy, screen);

	resources = XResourceManagerString(dpy);
	if (resources != NULL)
		xdb = XrmGetStringDatabase(resources);

	/* One theme source: xmenu.* in ~/.Xresources. */
	fontname = resource_or("xmenu.font",
	    "IBMPlexMono:pixelsize=20:antialias=true",
	    fontbuf, sizeof(fontbuf));
	fgname = resource_or("xmenu.foreground", "#f4f4f4",
	    fgbuf, sizeof(fgbuf));
	bgname = resource_or("xmenu.background", "#161616",
	    bgbuf, sizeof(bgbuf));
	accname = resource_or("xmenu.selbackground", "#b22222",
	    accbuf, sizeof(accbuf));
	dimname = resource_or("xmenu.separator", "#262626",
	    dimbuf, sizeof(dimbuf));
	tilename = resource_or("xmenu.tilebackground", "#101010",
	    tilebuf, sizeof(tilebuf));

	font = XftFontOpenName(dpy, screen, fontname);
	if (font == NULL) {
		fprintf(stderr, "obwall: cannot load font %s\n", fontname);
		exit(1);
	}
	if (!XftColorAllocName(dpy, visual, cmap, fgname, &fg) ||
	    !XftColorAllocName(dpy, visual, cmap, bgname, &bg) ||
	    !XftColorAllocName(dpy, visual, cmap, accname, &accent) ||
	    !XftColorAllocName(dpy, visual, cmap, dimname, &dim) ||
	    !XftColorAllocName(dpy, visual, cmap, tilename, &tilebg)) {
		fprintf(stderr, "obwall: cannot allocate colors\n");
		exit(1);
	}

	choose_monitor(&x, &y, &w, &h);
	monx = x;
	mony = y;
	winw = w;
	winh = h;

	memset(&wa, 0, sizeof(wa));
	wa.override_redirect = True;
	wa.background_pixel = bg.pixel;
	wa.event_mask = ExposureMask | KeyPressMask | ButtonPressMask |
	    StructureNotifyMask;

	win = XCreateWindow(dpy, root, monx, mony, winw, winh, 0, depth,
	    InputOutput, visual,
	    CWOverrideRedirect | CWBackPixel | CWEventMask, &wa);
	if (win == 0) {
		fprintf(stderr, "obwall: cannot create window\n");
		exit(1);
	}
	XStoreName(dpy, win, "obwall");

	gcv.graphics_exposures = False;
	gc = XCreateGC(dpy, win, GCGraphicsExposures, &gcv);
	XSetLineAttributes(dpy, gc, 1, LineSolid, CapButt, JoinMiter);

	XMapRaised(dpy, win);
	XSync(dpy, False);
	if (XGrabKeyboard(dpy, win, False, GrabModeAsync, GrabModeAsync,
	    CurrentTime) != GrabSuccess)
		fprintf(stderr, "obwall: could not grab keyboard\n");
	XSetInputFocus(dpy, win, RevertToPointerRoot, CurrentTime);

	imlib_context_set_display(dpy);
	imlib_context_set_visual(visual);
	imlib_context_set_colormap(cmap);
	imlib_set_cache_size(8 * 1024 * 1024);
}

static void
ensure_pixmap(void)
{
	if (pixmap != 0 && pixmap_w == winw && pixmap_h == winh)
		return;
	if (xftdraw != NULL) {
		XftDrawDestroy(xftdraw);
		xftdraw = NULL;
		xft_drawable = 0;
	}
	if (pixmap != 0) {
		XFreePixmap(dpy, pixmap);
		pixmap = 0;
	}
	pixmap = XCreatePixmap(dpy, win, winw, winh, depth);
	pixmap_w = winw;
	pixmap_h = winh;
}

static int
text_width_n(const char *s, int len)
{
	XGlyphInfo ext;

	if (len <= 0)
		return 0;
	XftTextExtentsUtf8(dpy, font, (const FcChar8 *)s, len, &ext);
	return (int)ext.xOff;
}

static int
text_width(const char *s)
{
	return text_width_n(s, (int)strlen(s));
}

static void
draw_text(XftDraw *xd, const XftColor *color, int x, int baseline,
    const char *s)
{
	if (s == NULL || s[0] == '\0')
		return;
	XftDrawStringUtf8(xd, color, font, x, baseline,
	    (const FcChar8 *)s, (int)strlen(s));
}

static void
draw_text_clipped(XftDraw *xd, const XftColor *color, int x, int baseline,
    const char *s, int maxw)
{
	const char *ellipsis = "...";
	char buf[PATH_LEN];
	int len;
	int ew;
	int lo;
	int hi;
	int mid;

	if (s == NULL || s[0] == '\0' || maxw <= 0)
		return;
	len = (int)strlen(s);
	if (text_width_n(s, len) <= maxw) {
		draw_text(xd, color, x, baseline, s);
		return;
	}
	ew = text_width(ellipsis);
	if (ew > maxw)
		return;
	lo = 0;
	hi = len;
	while (lo < hi) {
		mid = (lo + hi + 1) / 2;
		if (text_width_n(s, mid) + ew <= maxw)
			lo = mid;
		else
			hi = mid - 1;
	}
	while (lo > 0 && ((unsigned char)s[lo] & 0xc0) == 0x80)
		lo--;
	if (lo > (int)sizeof(buf) - 4)
		lo = (int)sizeof(buf) - 4;
	memcpy(buf, s, (size_t)lo);
	memcpy(buf + lo, ellipsis, 4);
	draw_text(xd, color, x, baseline, buf);
}

static void
fill_rect(int x, int y, int w, int h, unsigned long pixel)
{
	if (pixmap == 0 || w <= 0 || h <= 0)
		return;
	XSetForeground(dpy, gc, pixel);
	XFillRectangle(dpy, pixmap, gc, x, y, (unsigned)w, (unsigned)h);
}

static void
border_rect(int x, int y, int w, int h, int thickness, unsigned long pixel)
{
	if (pixmap == 0 || w <= 0 || h <= 0 || thickness <= 0)
		return;
	fill_rect(x, y, w, thickness, pixel);
	fill_rect(x, y + h - thickness, w, thickness, pixel);
	fill_rect(x, y, thickness, h, pixel);
	fill_rect(x + w - thickness, y, thickness, h, pixel);
}

static void
draw_centered_text(XftDraw *xd, const XftColor *color, int x, int y,
    int w, int h, const char *s)
{
	int tw;
	int tx;
	int baseline;

	tw = text_width(s);
	tx = x + (w - tw) / 2;
	baseline = y + h / 2 + (font->ascent - font->descent) / 2;
	if (tx < x)
		tx = x;
	draw_text(xd, color, tx, baseline, s);
}

static void
draw_thumbnail_cell(XftDraw *xd, int idx, int x, int y, int w, int h)
{
	struct item *it;
	Pixmap tp;

	it = &items[idx];
	tp = tile_get(idx, w, h);
	if (tp != 0) {
		XCopyArea(dpy, tp, pixmap, gc, 0, 0,
		    (unsigned)w, (unsigned)h, x, y);
		return;
	}

	fill_rect(x, y, w, h, tilebg.pixel);
	if (it->failed)
		draw_centered_text(xd, &dim, x, y, w, h, "unreadable");
	else
		draw_centered_text(xd, &dim, x, y, w, h, "...");
}

static void
clamp_top(void)
{
	int total_rows;
	int max_top;

	total_rows = (nitems + COLS - 1) / COLS;
	max_top = total_rows > ROWS ? total_rows - ROWS : 0;
	if (top_row < 0)
		top_row = 0;
	if (top_row > max_top)
		top_row = max_top;
}

static void
ensure_visible(void)
{
	int row;

	if (nitems == 0) {
		top_row = 0;
		return;
	}
	row = selected / COLS;
	if (row < top_row)
		top_row = row;
	if (row >= top_row + ROWS)
		top_row = row - ROWS + 1;
	clamp_top();
}

static void
draw(void)
{
	XftDraw *xd;
	char countbuf[64];
	char infobuf[PATH_LEN + 64];
	const char *controls;
	int header_h;
	int footer_h;
	int content_top;
	int content_bottom;
	int content_left;
	int content_right;
	int content_w;
	int content_h;
	int sb_space;
	int total_rows;
	int avail_w;
	int avail_h;
	int max_tile_h;
	int grid_w;
	int grid_h;
	int baseline;
	int count_w;
	int count_x;
	int title_max;
	int controls_w;
	int controls_x;
	int left_max;
	int i;
	int idx;
	int row;
	int col;
	int tx;
	int ty;
	int track_x;
	int track_y;
	int track_h;
	int thumb_h;
	int thumb_y;
	int max_top;

	if (dpy == NULL || win == 0)
		return;
	ensure_pixmap();
	if (pixmap == 0)
		return;

	fill_rect(0, 0, winw, winh, bg.pixel);

	header_h = font->height + 2 * PAD;
	footer_h = font->height + 2 * PAD;
	content_top = header_h + MARGIN;
	content_bottom = winh - footer_h - MARGIN;
	content_left = MARGIN;
	content_right = winw - MARGIN;

	total_rows = (nitems + COLS - 1) / COLS;
	sb_space = total_rows > ROWS ? SCROLL_W + SCROLL_GAP : 0;
	content_right -= sb_space;
	content_w = content_right - content_left;
	content_h = content_bottom - content_top;
	if (content_w < 1)
		content_w = 1;
	if (content_h < 1)
		content_h = 1;

	avail_w = content_w - (COLS - 1) * GAP;
	avail_h = content_h - (ROWS - 1) * GAP;
	if (avail_w < 1)
		avail_w = 1;
	if (avail_h < 1)
		avail_h = 1;
	tile_w = avail_w / COLS;
	tile_h = tile_w * 9 / 16;
	max_tile_h = avail_h / ROWS;
	if (tile_h > max_tile_h) {
		tile_h = max_tile_h;
		tile_w = tile_h * 16 / 9;
	}
	if (tile_w < 1)
		tile_w = 1;
	if (tile_h < 1)
		tile_h = 1;
	grid_w = COLS * tile_w + (COLS - 1) * GAP;
	grid_h = ROWS * tile_h + (ROWS - 1) * GAP;
	grid_x = content_left + (content_w - grid_w) / 2;
	grid_y = content_top + (content_h - grid_h) / 2;
	if (grid_x < content_left)
		grid_x = content_left;
	if (grid_y < content_top)
		grid_y = content_top;

	if (xftdraw == NULL || xft_drawable != pixmap) {
		if (xftdraw != NULL)
			XftDrawDestroy(xftdraw);
		xftdraw = XftDrawCreate(dpy, pixmap, visual, cmap);
		xft_drawable = pixmap;
	}
	xd = xftdraw;
	if (xd == NULL)
		return;

	baseline = PAD + font->ascent;
	snprintf(countbuf, sizeof(countbuf), "%d image%s", nitems,
	    nitems == 1 ? "" : "s");
	count_w = text_width(countbuf);
	count_x = winw - MARGIN - count_w;
	if (count_x < MARGIN)
		count_x = MARGIN;
	title_max = count_x - MARGIN - 24;
	if (title_max < 1)
		title_max = 1;
	draw_text_clipped(xd, &fg, MARGIN, baseline, "Wallpapers",
	    title_max);
	draw_text(xd, &dim, count_x, baseline, countbuf);
	fill_rect(0, header_h - 1, winw, 1, dim.pixel);

	for (i = 0; i < COLS * ROWS; i++) {
		idx = top_row * COLS + i;
		row = i / COLS;
		col = i % COLS;
		tx = grid_x + col * (tile_w + GAP);
		ty = grid_y + row * (tile_h + GAP);
		if (idx >= nitems)
			continue;
		draw_thumbnail_cell(xd, idx, tx, ty, tile_w, tile_h);
		if (idx == selected)
			border_rect(tx, ty, tile_w, tile_h, 3, accent.pixel);
		else
			border_rect(tx, ty, tile_w, tile_h, 1, dim.pixel);
		if (current_path[0] != '\0' &&
		    strcmp(items[idx].path, current_path) == 0)
			fill_rect(tx + tile_w - 18, ty + 10, 8, 8,
			    accent.pixel);
	}

	if (total_rows > ROWS) {
		track_x = winw - MARGIN - SCROLL_W;
		track_y = content_top;
		track_h = content_h;
		fill_rect(track_x, track_y, SCROLL_W, track_h, dim.pixel);
		thumb_h = track_h * ROWS / total_rows;
		if (thumb_h < 24)
			thumb_h = 24;
		if (thumb_h > track_h)
			thumb_h = track_h;
		max_top = total_rows - ROWS;
		thumb_y = track_y;
		if (max_top > 0)
			thumb_y += (track_h - thumb_h) * top_row / max_top;
		fill_rect(track_x, thumb_y, SCROLL_W, thumb_h, accent.pixel);
	}

	fill_rect(0, winh - footer_h, winw, 1, dim.pixel);
	baseline = winh - footer_h + PAD + font->ascent;
	controls = "arrows move    Enter apply    Esc close";
	if (text_width(controls) > winw / 2)
		controls = "Enter apply    Esc close";
	if (text_width(controls) > winw / 2)
		controls = "Enter  Esc";
	controls_w = text_width(controls);
	controls_x = winw - MARGIN - controls_w;
	if (controls_x < MARGIN)
		controls_x = MARGIN;
	left_max = controls_x - MARGIN - 24;
	if (left_max < 1)
		left_max = 1;

	if (status_text[0] != '\0') {
		draw_text_clipped(xd, status_error ? &accent : &fg,
		    MARGIN, baseline, status_text, left_max);
	} else if (nitems > 0) {
		snprintf(infobuf, sizeof(infobuf), "%d / %d  %s",
		    selected + 1, nitems, items[selected].name);
		draw_text_clipped(xd, &fg, MARGIN, baseline, infobuf,
		    left_max);
	} else {
		snprintf(infobuf, sizeof(infobuf), "No images in %s",
		    wall_dir);
		draw_text_clipped(xd, &dim, MARGIN, baseline, infobuf,
		    left_max);
	}
	draw_text(xd, &dim, controls_x, baseline, controls);

	XCopyArea(dpy, pixmap, win, gc, 0, 0, winw, winh, 0, 0);
	XFlush(dpy);
}

static void
select_index(int idx)
{
	if (nitems == 0) {
		selected = 0;
		top_row = 0;
		status_text[0] = '\0';
		status_error = 0;
		dirty = 1;
		return;
	}
	if (idx < 0)
		idx = 0;
	if (idx >= nitems)
		idx = nitems - 1;
	selected = idx;
	status_text[0] = '\0';
	status_error = 0;
	ensure_visible();
	dirty = 1;
}

static void
move_left(void)
{
	if (selected % COLS > 0)
		select_index(selected - 1);
}

static void
move_right(void)
{
	if (selected % COLS < COLS - 1 && selected + 1 < nitems)
		select_index(selected + 1);
}

static void
move_up(void)
{
	if (selected - COLS >= 0)
		select_index(selected - COLS);
}

static void
move_down(void)
{
	if (selected + COLS < nitems)
		select_index(selected + COLS);
}

static void
move_page(int dir)
{
	int col;
	int idx;
	int max_row;
	int row;

	if (nitems == 0)
		return;
	row = selected / COLS;
	col = selected % COLS;
	row += dir * ROWS;
	if (row < 0)
		row = 0;
	max_row = (nitems - 1) / COLS;
	if (row > max_row)
		row = max_row;
	idx = row * COLS + col;
	if (idx >= nitems)
		idx = nitems - 1;
	selected = idx;
	top_row = row;
	clamp_top();
	ensure_visible();
	status_text[0] = '\0';
	status_error = 0;
	dirty = 1;
}

static int
write_file_atomic(const char *path, const char *data)
{
	char tmp[PATH_LEN + 64];
	const char *p;
	size_t len;
	ssize_t n;
	int fd;

	snprintf(tmp, sizeof(tmp), "%s.tmp.%ld", path, (long)getpid());
	fd = open(tmp, O_WRONLY | O_CREAT | O_TRUNC, 0600);
	if (fd < 0)
		return -1;
	p = data;
	len = strlen(data);
	while (len > 0) {
		n = write(fd, p, len);
		if (n < 0) {
			if (errno == EINTR)
				continue;
			close(fd);
			unlink(tmp);
			return -1;
		}
		p += n;
		len -= (size_t)n;
	}
	if (close(fd) != 0) {
		unlink(tmp);
		return -1;
	}
	if (rename(tmp, path) != 0) {
		unlink(tmp);
		return -1;
	}
	return 0;
}

static int
write_state(int idx)
{
	char buf[64];
	char pathbuf[PATH_LEN + 2];

	snprintf(buf, sizeof(buf), "%d\n", idx);
	if (write_file_atomic(state_idx, buf) != 0)
		return -1;
	snprintf(pathbuf, sizeof(pathbuf), "%s\n", items[idx].path);
	if (write_file_atomic(state_path, pathbuf) != 0)
		return -1;
	return 0;
}

static int
apply_path(const char *path, char *err, size_t errlen)
{
	pid_t pid;
	int status;

	pid = fork();
	if (pid < 0) {
		snprintf(err, errlen, "fork: %s", strerror(errno));
		return -1;
	}
	if (pid == 0) {
		execlp("feh", "feh", "--bg-fill", "--no-fehbg", path,
		    (char *)NULL);
		_exit(127);
	}
	while (waitpid(pid, &status, 0) < 0) {
		if (errno != EINTR) {
			snprintf(err, errlen, "waitpid: %s", strerror(errno));
			return -1;
		}
	}
	if (WIFEXITED(status) && WEXITSTATUS(status) == 0)
		return 0;
	if (WIFEXITED(status))
		snprintf(err, errlen, "feh exited %d",
		    WEXITSTATUS(status));
	else if (WIFSIGNALED(status))
		snprintf(err, errlen, "feh killed by signal %d",
		    WTERMSIG(status));
	else
		snprintf(err, errlen, "feh failed");
	return -1;
}

static void
apply_selected(void)
{
	char err[512];

	if (nitems == 0)
		return;
	snprintf(status_text, sizeof(status_text), "Applying %s",
	    items[selected].name);
	status_error = 0;
	ensure_visible_thumbs(0);
	draw();
	XFlush(dpy);

	if (apply_path(items[selected].path, err, sizeof(err)) != 0) {
		snprintf(status_text, sizeof(status_text), "%s", err);
		status_error = 1;
		dirty = 1;
		return;
	}
	if (write_state(selected) != 0)
		fprintf(stderr, "obwall: could not write wallpaper state\n");
	copy_string(current_path, sizeof(current_path),
	    items[selected].path);
	quit = 1;
}

static int
hit_test(int x, int y)
{
	int c;
	int idx;
	int r;
	int tx;
	int ty;

	if (nitems == 0)
		return -1;
	for (r = 0; r < ROWS; r++) {
		for (c = 0; c < COLS; c++) {
			idx = (top_row + r) * COLS + c;
			if (idx >= nitems)
				continue;
			tx = grid_x + c * (tile_w + GAP);
			ty = grid_y + r * (tile_h + GAP);
			if (x >= tx && x < tx + tile_w &&
			    y >= ty && y < ty + tile_h)
				return idx;
		}
	}
	return -1;
}

static void
handle_button(XButtonEvent *bev)
{
	long long now;
	int idx;

	if (preparing)
		return;
	if (bev->button == Button4) {
		move_up();
		return;
	}
	if (bev->button == Button5) {
		move_down();
		return;
	}
	if (bev->button != Button1)
		return;
	idx = hit_test(bev->x, bev->y);
	if (idx < 0)
		return;
	now = now_ms();
	if (idx == last_click_item && now - last_click_ms < 400) {
		last_click_item = -1;
		selected = idx;
		apply_selected();
		return;
	}
	last_click_item = idx;
	last_click_ms = now;
	select_index(idx);
}

static void
rescan(void)
{
	char keep[PATH_LEN];
	int i;

	keep[0] = '\0';
	if (nitems > 0)
		copy_string(keep, sizeof(keep), items[selected].path);
	tile_clear();
	if (scan() != 0) {
		nitems = 0;
		selected = 0;
		top_row = 0;
		snprintf(status_text, sizeof(status_text),
		    "Cannot read %s", wall_dir);
		status_error = 1;
		dirty = 1;
		return;
	}
	selected = 0;
	if (keep[0] != '\0') {
		for (i = 0; i < nitems; i++) {
			if (strcmp(items[i].path, keep) == 0) {
				selected = i;
				break;
			}
		}
	}
	top_row = selected / COLS;
	clamp_top();
	ensure_visible();
	status_text[0] = '\0';
	status_error = 0;
	preparing = 1;
	ensure_visible_thumbs(1);
	preparing = 0;
	dirty = 1;
}

static void
handle_key(XKeyEvent *kev)
{
	KeySym ks;
	KeySym lower;
	KeySym upper;

	ks = XLookupKeysym(kev, 0);
	if (ks == NoSymbol)
		return;
	XConvertCase(ks, &lower, &upper);
	ks = lower;

	if (preparing) {
		if (ks == XK_Escape || ks == XK_q)
			quit = 1;
		return;
	}

	switch (ks) {
	case XK_Escape:
	case XK_q:
		quit = 1;
		break;
	case XK_Left:
	case XK_h:
		move_left();
		break;
	case XK_Right:
	case XK_l:
	case XK_Tab:
		move_right();
		break;
	case XK_Up:
	case XK_k:
		move_up();
		break;
	case XK_Down:
	case XK_j:
		move_down();
		break;
	case XK_Page_Up:
		move_page(-1);
		break;
	case XK_Page_Down:
		move_page(1);
		break;
	case XK_Home:
		select_index(0);
		break;
	case XK_End:
		select_index(nitems - 1);
		break;
	case XK_Return:
	case XK_KP_Enter:
	case XK_space:
		apply_selected();
		break;
	case XK_r:
		rescan();
		break;
	default:
		break;
	}
}

static void
dispatch_event(XEvent *ev)
{
	switch (ev->type) {
	case Expose:
		if (ev->xexpose.count == 0)
			dirty = 1;
		break;
	case KeyPress:
		handle_key(&ev->xkey);
		break;
	case ButtonPress:
		handle_button(&ev->xbutton);
		break;
	case ConfigureNotify:
		if (ev->xconfigure.width != winw ||
		    ev->xconfigure.height != winh) {
			winw = ev->xconfigure.width;
			winh = ev->xconfigure.height;
			tile_clear();
			dirty = 1;
		}
		break;
	default:
		break;
	}
}

static void
pump_events(void)
{
	XEvent ev;

	while (XPending(dpy) > 0) {
		XNextEvent(dpy, &ev);
		dispatch_event(&ev);
	}
}

/*
 * Generate thumbnails for the visible page first. Images further down the
 * list are generated as they scroll into view, or by `obwall --cache` from the
 * X session. This keeps a large library from blocking the first frame.
 */
static void
ensure_visible_thumbs(int show_progress)
{
	int done;
	int end;
	int failed;
	int i;
	int missing;
	int start;

	if (nitems == 0)
		return;

	start = top_row * COLS;
	if (start >= nitems)
		return;
	end = start + COLS * ROWS;
	if (end > nitems)
		end = nitems;

	missing = 0;
	for (i = start; i < end; i++) {
		if (!items[i].thumb_ready && !items[i].failed)
			missing++;
	}
	if (missing == 0)
		return;

	done = 0;
	failed = 0;
	for (i = start; i < end; i++) {
		if (items[i].thumb_ready || items[i].failed)
			continue;
		done++;
		if (show_progress) {
			snprintf(status_text, sizeof(status_text),
			    "Preparing thumbnails  %d / %d", done, missing);
			status_error = 0;
			draw();
			pump_events();
			if (quit)
				return;
		}
		if (make_thumb(&items[i]) == 0) {
			items[i].thumb_ready = 1;
		} else {
			items[i].failed = 1;
			failed++;
			fprintf(stderr, "obwall: cannot read %s\n",
			    items[i].path);
		}
	}
	if (show_progress) {
		status_text[0] = '\0';
		status_error = 0;
	}
	if (failed > 0)
		fprintf(stderr, "obwall: %d thumbnail(s) failed\n", failed);
}

static int
read_first_line(const char *path, char *buf, size_t n)
{
	FILE *f;
	size_t len;

	f = fopen(path, "r");
	if (f == NULL)
		return -1;
	if (fgets(buf, (int)n, f) == NULL) {
		fclose(f);
		return -1;
	}
	fclose(f);
	len = strlen(buf);
	while (len > 0 && (buf[len - 1] == '\n' || buf[len - 1] == '\r'))
		buf[--len] = '\0';
	return 0;
}

static void
initial_selection(void)
{
	char saved[PATH_LEN];
	char idxbuf[64];
	char *end;
	long v;
	int i;
	int idx;

	selected = 0;
	top_row = 0;
	current_path[0] = '\0';
	if (nitems == 0)
		return;

	if (read_first_line(state_path, saved, sizeof(saved)) == 0 &&
	    saved[0] != '\0') {
		copy_string(current_path, sizeof(current_path), saved);
		for (i = 0; i < nitems; i++) {
			if (strcmp(items[i].path, saved) == 0) {
				selected = i;
				top_row = selected / COLS;
				clamp_top();
				return;
			}
		}
	}

	idx = 0;
	if (read_first_line(state_idx, idxbuf, sizeof(idxbuf)) == 0) {
		v = strtol(idxbuf, &end, 10);
		if (end != idxbuf && *end == '\0' && v >= 0)
			idx = (int)(v % nitems);
	}
	selected = idx;
	copy_string(current_path, sizeof(current_path),
	    items[selected].path);
	top_row = selected / COLS;
	clamp_top();
}

static void
cleanup(void)
{
	if (dpy == NULL)
		return;
	tile_clear();
	XUngrabKeyboard(dpy, CurrentTime);
	if (xftdraw != NULL) {
		XftDrawDestroy(xftdraw);
		xftdraw = NULL;
	}
	if (pixmap != 0) {
		XFreePixmap(dpy, pixmap);
		pixmap = 0;
	}
	if (gc != 0) {
		XFreeGC(dpy, gc);
		gc = 0;
	}
	if (win != 0) {
		XDestroyWindow(dpy, win);
		win = 0;
	}
	if (font != NULL)
		XftFontClose(dpy, font);
	XftColorFree(dpy, visual, cmap, &fg);
	XftColorFree(dpy, visual, cmap, &dim);
	XftColorFree(dpy, visual, cmap, &accent);
	XftColorFree(dpy, visual, cmap, &bg);
	XftColorFree(dpy, visual, cmap, &tilebg);
	if (xdb != NULL)
		XrmDestroyDatabase(xdb);
	XCloseDisplay(dpy);
	dpy = NULL;
}

static void
usage(FILE *out)
{
	fprintf(out, "usage: obwall [--list] [--cache] [directory]\n");
	fprintf(out, "  --list   print the scanned wallpapers in chooser order\n");
	fprintf(out, "  --cache  generate missing thumbnails and exit\n");
	fprintf(out, "  directory defaults to $OBWALL_DIR or "
	    "~/Pictures/Wallpaper\n");
}

int
main(int argc, char **argv)
{
	const char *dirarg;
	int cache;
	int failed;
	int i;
	int list;

	dirarg = NULL;
	cache = 0;
	list = 0;
	for (i = 1; i < argc; i++) {
		if (strcmp(argv[i], "--list") == 0) {
			list = 1;
		} else if (strcmp(argv[i], "--cache") == 0) {
			cache = 1;
		} else if (strcmp(argv[i], "--help") == 0 ||
		    strcmp(argv[i], "-h") == 0) {
			usage(stdout);
			return 0;
		} else if (argv[i][0] == '-') {
			fprintf(stderr, "obwall: unknown option %s\n",
			    argv[i]);
			usage(stderr);
			return 2;
		} else if (dirarg == NULL) {
			dirarg = argv[i];
		} else {
			fprintf(stderr, "obwall: too many directories\n");
			usage(stderr);
			return 2;
		}
	}

	setlocale(LC_ALL, "");
	init_paths(dirarg);
	imlib_set_cache_size(8 * 1024 * 1024);

	if (scan() != 0) {
		fprintf(stderr, "obwall: cannot read %s: %s\n", wall_dir,
		    strerror(errno));
		if (list || cache)
			return 1;
	}

	if (list) {
		for (i = 0; i < nitems; i++)
			printf("%d\t%s\n", i, items[i].path);
		return 0;
	}

	if (cache) {
		failed = 0;
		for (i = 0; i < nitems; i++) {
			if (items[i].thumb_ready)
				continue;
			if (make_thumb(&items[i]) == 0) {
				items[i].thumb_ready = 1;
			} else {
				failed++;
				fprintf(stderr, "obwall: cannot read %s\n",
				    items[i].path);
			}
		}
		if (failed > 0)
			fprintf(stderr, "obwall: %d thumbnail(s) failed\n",
			    failed);
		return failed > 0 ? 1 : 0;
	}

	init_x();
	initial_selection();
	preparing = 1;
	ensure_visible_thumbs(1);
	preparing = 0;
	if (!quit) {
		ensure_visible_thumbs(0);
		draw();
		dirty = 0;
	}

	while (!quit) {
		XEvent ev;

		XNextEvent(dpy, &ev);
		dispatch_event(&ev);
		while (!quit && XPending(dpy) > 0) {
			XNextEvent(dpy, &ev);
			dispatch_event(&ev);
		}
		if (quit)
			break;
		if (dirty) {
			ensure_visible_thumbs(0);
			draw();
			dirty = 0;
		}
	}

	cleanup();
	return 0;
}
