GO ?= go
CC ?= cc
X11BASE ?= /usr/X11R6
BINDIR ?= $(HOME)/.local/bin
LIBDIR ?= $(HOME)/.local/libexec/obdesk

CFLAGS += -I$(X11BASE)/include -I$(X11BASE)/include/freetype2 -O2 -Wall
LDFLAGS += -L$(X11BASE)/lib
LDLIBS += -lX11 -lXft -lXrender -lfontconfig

.PHONY: all install clean test

all: obdeskd obctl obhud obhold obwaitwin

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

install: all
	mkdir -p $(BINDIR) $(LIBDIR)
	cp obdeskd obctl $(BINDIR)/
	cp obhud obhold obwaitwin $(LIBDIR)/

test:
	$(GO) test ./...

clean:
	rm -f obdeskd obctl obhud obhold obwaitwin
