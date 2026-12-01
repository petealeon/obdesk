/*
 * obwaitwin - wait for an application's X window.
 *
 * Usage: obwaitwin -pid PID -class COMM [-timeout SECONDS]
 *
 * Exits 0 when a viewable window belonging to PID (via _NET_WM_PID) or
 * matching COMM (via WM_CLASS) appears. Exits 1 if the process goes away
 * first, the display cannot be opened, or the timeout expires.
 *
 * The window manager may reparent client windows, so the tree is scanned
 * recursively. cwm uses short-lived frame windows; checking the client window
 * itself is what matters.
 */
#include <errno.h>
#include <poll.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <time.h>
#include <unistd.h>

#include <X11/Xatom.h>
#include <X11/Xlib.h>
#include <X11/Xutil.h>

static Display *dpy;
static Window root;
static Atom net_wm_pid;
static long want_pid;
static const char *want_class;
static int found;

static long long
now_ms(void)
{
	struct timespec ts;

	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (long long)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

static int
ignore_errors(Display *d, XErrorEvent *e)
{
	(void)d;
	(void)e;
	return 0;
}

static int
ci_contains(const char *haystack, const char *needle)
{
	size_t nlen;

	if (haystack == NULL || needle == NULL || *haystack == '\0' ||
	    *needle == '\0')
		return 0;
	nlen = strlen(needle);
	for (; *haystack != '\0'; haystack++) {
		if (strncasecmp(haystack, needle, nlen) == 0)
			return 1;
	}
	return 0;
}

static int
class_matches(const char *got)
{
	if (want_class == NULL || *want_class == '\0' || got == NULL)
		return 0;
	return ci_contains(got, want_class) || ci_contains(want_class, got);
}

static int
window_matches(Window w)
{
	XWindowAttributes attr;
	XClassHint hint;
	Atom type;
	int format;
	unsigned long nitems, after;
	unsigned char *prop = NULL;
	int match = 0;

	if (XGetWindowAttributes(dpy, w, &attr) == 0)
		return 0;
	if (attr.map_state != IsViewable)
		return 0;

	if (want_pid > 0) {
		if (XGetWindowProperty(dpy, w, net_wm_pid, 0, 1, False,
		    XA_CARDINAL, &type, &format, &nitems, &after, &prop) ==
		    Success && prop != NULL && type == XA_CARDINAL &&
		    format == 32 && nitems > 0) {
			if ((long)*(unsigned long *)prop == want_pid)
				match = 1;
		}
		if (prop != NULL) {
			XFree(prop);
			prop = NULL;
		}
	}

	if (!match && want_class != NULL && *want_class != '\0') {
		if (XGetClassHint(dpy, w, &hint) != 0) {
			if (class_matches(hint.res_name) ||
			    class_matches(hint.res_class))
				match = 1;
			if (hint.res_name != NULL)
				XFree(hint.res_name);
			if (hint.res_class != NULL)
				XFree(hint.res_class);
		}
	}

	return match;
}

static void
scan_window(Window w, int depth)
{
	Window root_ret, parent_ret, *children = NULL;
	unsigned int nchildren = 0;

	if (found || depth > 4)
		return;
	if (window_matches(w)) {
		found = 1;
		return;
	}
	if (XQueryTree(dpy, w, &root_ret, &parent_ret, &children,
	    &nchildren) == 0)
		return;
	for (unsigned int i = 0; i < nchildren && !found; i++)
		scan_window(children[i], depth + 1);
	if (children != NULL)
		XFree(children);
}

static void
scan_all(void)
{
	scan_window(root, 0);
}

static int
process_alive(pid_t pid)
{
	char cmd[128];
	char line[64];
	FILE *f;
	int alive = 1;

	if (kill(pid, 0) != 0 && errno == ESRCH)
		return 0;
	snprintf(cmd, sizeof(cmd), "ps -p %ld -o stat= 2>/dev/null",
	    (long)pid);
	f = popen(cmd, "r");
	if (f == NULL)
		return alive;
	if (fgets(line, sizeof(line), f) == NULL)
		alive = 0;
	else if (strchr(line, 'Z') != NULL)
		alive = 0;
	pclose(f);
	return alive;
}

static int
parse_args(int argc, char **argv, int *timeout)
{
	int i;

	for (i = 1; i < argc; i++) {
		if ((strcmp(argv[i], "-pid") == 0 ||
		    strcmp(argv[i], "-p") == 0) && i + 1 < argc) {
			want_pid = strtol(argv[++i], NULL, 10);
		} else if ((strcmp(argv[i], "-class") == 0 ||
		    strcmp(argv[i], "-c") == 0) && i + 1 < argc) {
			want_class = argv[++i];
		} else if ((strcmp(argv[i], "-timeout") == 0 ||
		    strcmp(argv[i], "-t") == 0) && i + 1 < argc) {
			*timeout = atoi(argv[++i]);
			if (*timeout < 0)
				*timeout = 0;
		} else {
			return 0;
		}
	}
	return 1;
}

int
main(int argc, char **argv)
{
	struct pollfd pfd;
	long long start, deadline, lastcheck = 0;
	int timeout = 120;

	if (!parse_args(argc, argv, &timeout) ||
	    (want_pid <= 0 && (want_class == NULL || *want_class == '\0'))) {
		fprintf(stderr,
		    "usage: obwaitwin -pid PID -class COMM "
		    "[-timeout SECONDS]\n");
		return 1;
	}

	XSetErrorHandler(ignore_errors);
	dpy = XOpenDisplay(NULL);
	if (dpy == NULL) {
		fprintf(stderr, "obwaitwin: cannot open display\n");
		return 1;
	}
	root = DefaultRootWindow(dpy);
	net_wm_pid = XInternAtom(dpy, "_NET_WM_PID", False);
	XSelectInput(dpy, root, SubstructureNotifyMask);

	/*
	 * The window may already be mapped before this helper starts, for
	 * example when the process is detected one poll after the map.
	 */
	scan_all();
	if (found) {
		XCloseDisplay(dpy);
		return 0;
	}

	start = now_ms();
	deadline = start + (long long)timeout * 1000;
	pfd.fd = ConnectionNumber(dpy);
	pfd.events = POLLIN;

	for (;;) {
		long long now = now_ms();
		int wait = 250;

		if (deadline > 0 && now >= deadline)
			break;
		if (deadline > 0 && deadline - now < wait)
			wait = (int)(deadline - now);

		if (poll(&pfd, 1, wait) < 0) {
			if (errno == EINTR)
				continue;
			break;
		}

		while (XPending(dpy) > 0) {
			XEvent ev;
			XNextEvent(dpy, &ev);
			switch (ev.type) {
			case MapNotify:
				scan_window(ev.xmap.window, 0);
				break;
			case CreateNotify:
				scan_window(ev.xcreatewindow.window, 0);
				break;
			case ReparentNotify:
				scan_window(ev.xreparent.window, 0);
				break;
			default:
				break;
			}
			if (found) {
				XCloseDisplay(dpy);
				return 0;
			}
		}

		if (found) {
			XCloseDisplay(dpy);
			return 0;
		}

		if (want_pid > 0 && now - lastcheck >= 1000) {
			lastcheck = now;
			if (!process_alive((pid_t)want_pid))
				break;
		}
	}

	XCloseDisplay(dpy);
	return 1;
}
