/*
 * obhold - keep sndiod's default device open for the session.
 *
 * sndiod releases a logical device, and the controls attached to it, when the
 * last client disconnects. A control connection counts as a client, so keeping
 * one open means sndioctl can still see and change the controls while no
 * application is playing.
 *
 * With -p it opens a silent playback stream instead. That mode also works on
 * sndiod versions that only populate server.device display names once the
 * hardware has been opened. It writes zero samples, so it is inaudible; use it
 * only if the control connection leaves the device list names empty.
 *
 * The process is intentionally tiny. It reconnects on its own when sndiod is
 * restarted, so obdeskd does not have to watch it.
 */
#include <errno.h>
#include <poll.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include <sndio.h>

static volatile sig_atomic_t quit;

static void
onsignal(int sig)
{
	(void)sig;
	quit = 1;
}

static void
sleep_ms(int ms)
{
	while (ms > 0 && !quit) {
		int step = ms > 100 ? 100 : ms;
		usleep((useconds_t)step * 1000);
		ms -= step;
	}
}

static void
hold_control(const char *dev, int verbose)
{
	struct sioctl_hdl *hdl;
	struct pollfd pfd;
	int nfds;

	for (;;) {
		hdl = sioctl_open(dev, SIOCTL_READ, 0);
		if (hdl == NULL) {
			if (verbose)
				fprintf(stderr, "obhold: cannot open %s: %s\n",
				    dev, strerror(errno));
			sleep_ms(2000);
			if (quit)
				return;
			continue;
		}
		if (verbose)
			fprintf(stderr, "obhold: holding control %s\n", dev);

		for (;;) {
			if (quit)
				break;
			nfds = sioctl_pollfd(hdl, &pfd, 1);
			if (nfds == 0)
				break;
			if (poll(&pfd, (nfds_t)nfds, 500) < 0) {
				if (errno == EINTR)
					continue;
				break;
			}
			if (sioctl_revents(hdl, &pfd) &
			    (POLLHUP | POLLERR | POLLNVAL))
				break;
		}

		sioctl_close(hdl);
		if (quit)
			return;
		sleep_ms(200);
	}
}

static void
hold_playback(const char *dev, int verbose)
{
	struct sio_hdl *hdl;
	struct sio_par par;
	static char silence[4096];
	size_t n;

	for (;;) {
		hdl = sio_open(dev, SIO_PLAY, 0);
		if (hdl == NULL) {
			if (verbose)
				fprintf(stderr, "obhold: cannot play %s: %s\n",
				    dev, strerror(errno));
			sleep_ms(2000);
			if (quit)
				return;
			continue;
		}

		sio_initpar(&par);
		par.bits = 16;
		par.sig = 1;
		par.le = 1;
		par.pchan = 2;
		par.rate = 48000;
		par.appbufsz = par.rate / 10;
		if (!sio_setpar(hdl, &par) || !sio_getpar(hdl, &par) ||
		    !sio_start(hdl)) {
			if (verbose)
				fprintf(stderr,
				    "obhold: cannot start silent stream\n");
			sio_close(hdl);
			sleep_ms(1000);
			if (quit)
				return;
			continue;
		}
		if (verbose)
			fprintf(stderr, "obhold: holding playback %s\n", dev);

		while (!quit) {
			n = sio_write(hdl, silence, sizeof(silence));
			if (n == 0)
				break;
		}

		sio_stop(hdl);
		sio_close(hdl);
		if (quit)
			return;
		sleep_ms(200);
	}
}

int
main(int argc, char **argv)
{
	const char *dev = "snd/default";
	struct sigaction sa;
	int ch;
	int verbose = 0;
	int playback = 0;

	while ((ch = getopt(argc, argv, "d:pv")) != -1) {
		switch (ch) {
		case 'd':
			dev = optarg;
			break;
		case 'p':
			playback = 1;
			break;
		case 'v':
			verbose = 1;
			break;
		default:
			fprintf(stderr, "usage: obhold [-v] [-p] [-d device]\n");
			return 1;
		}
	}

	memset(&sa, 0, sizeof(sa));
	sa.sa_handler = onsignal;
	sigemptyset(&sa.sa_mask);
	(void)sigaction(SIGINT, &sa, NULL);
	(void)sigaction(SIGTERM, &sa, NULL);
	(void)sigaction(SIGHUP, &sa, NULL);

	if (playback)
		hold_playback(dev, verbose);
	else
		hold_control(dev, verbose);
	return 0;
}
