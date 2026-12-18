GO ?= go
CC ?= cc
ODIN ?= odin
X11BASE ?= /usr/X11R6
BINDIR ?= $(HOME)/.local/bin
LIBDIR ?= $(HOME)/.local/libexec/obdesk

CFLAGS += -I$(X11BASE)/include -I$(X11BASE)/include/freetype2 -O2 -Wall
LDFLAGS += -L$(X11BASE)/lib
LDLIBS += -lX11 -lXft -lXrender -lfontconfig

# Imlib2 lives under /usr/local on OpenBSD. Override these variables if your
# headers or libraries are somewhere else.
IMLIB_CFLAGS ?= -I/usr/local/include
IMLIB_LIBS ?= -L/usr/local/lib -lImlib2

.PHONY: all install bind clean test fpicker install-fpicker

all: obdeskd obctl obhud obhold obwaitwin obmenu obwall

# Plain globs work in both GNU make and OpenBSD bmake. Avoid $(wildcard):
# bmake has no such function, which would silently drop the Go prerequisites
# and leave stale binaries after a pull.
GOSRC = cmd/*/*.go internal/*/*.go go.mod

obdeskd: $(GOSRC)
	$(GO) build -o $@ ./cmd/obdeskd

obctl: $(GOSRC)
	$(GO) build -o $@ ./cmd/obctl

obhud: hud/obhud.c
	$(CC) $(CFLAGS) -o $@ $< $(LDFLAGS) $(LDLIBS)

obhold: hud/obhold.c
	$(CC) $(CFLAGS) -o $@ $< $(LDFLAGS) -lsndio

obwaitwin: hud/obwaitwin.c
	$(CC) $(CFLAGS) -o $@ $< $(LDFLAGS) $(LDLIBS)

obmenu: hud/obmenu.c
	$(CC) $(CFLAGS) -o $@ $< $(LDFLAGS) $(LDLIBS) -lXrandr

obwall: wall/obwall.c
	$(CC) $(CFLAGS) $(IMLIB_CFLAGS) -o $@ $< $(LDFLAGS) $(IMLIB_LIBS) -lXrandr $(LDLIBS)

# fpicker is Odin-only, so it is not part of `all`. The rest of obdesk builds
# without an Odin installation.
fpicker:
	ODIN=$(ODIN) sh cmd/fpicker/build.sh

install-fpicker: fpicker
	mkdir -p $(BINDIR)
	cp fpicker $(BINDIR)/

install: all
	mkdir -p $(BINDIR) $(LIBDIR)
	cp obdeskd obctl obwall $(BINDIR)/
	cp tools/cycle-wallpaper $(BINDIR)/
	cp obhud obhold obwaitwin obmenu $(LIBDIR)/

bind:
	sh tools/install-snippets.sh

test:
	$(GO) test ./...

clean:
	rm -f obdeskd obctl obhud obhold obwaitwin obmenu obwall fpicker
