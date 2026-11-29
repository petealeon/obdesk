GO ?= go
CC ?= cc
X11BASE ?= /usr/X11R6
BINDIR ?= $(HOME)/.local/bin
LIBDIR ?= $(HOME)/.local/libexec/obdesk

CFLAGS += -I$(X11BASE)/include -I$(X11BASE)/include/freetype2 -O2 -Wall
LDFLAGS += -L$(X11BASE)/lib
LDLIBS += -lX11 -lXft -lXrender -lfontconfig

.PHONY: all install clean test

all: obdeskd obctl obhud

obdeskd: $(wildcard cmd/obdeskd/*.go) $(wildcard internal/*/*.go) go.mod
	$(GO) build -o $@ ./cmd/obdeskd

obctl: $(wildcard cmd/obctl/*.go) $(wildcard internal/*/*.go) go.mod
	$(GO) build -o $@ ./cmd/obctl

obhud: hud/obhud.c
	$(CC) $(CFLAGS) -o $@ $< $(LDFLAGS) $(LDLIBS)

install: all
	mkdir -p $(BINDIR) $(LIBDIR)
	cp obdeskd obctl $(BINDIR)/
	cp obhud $(LIBDIR)/

test:
	$(GO) test ./...

clean:
	rm -f obdeskd obctl obhud
