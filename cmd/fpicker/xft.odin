// Minimal Xft bindings. vendor:x11/xlib covers Xlib; Xft is a small C API and
// is not vendored, so we declare just the pieces the picker needs.
package main

import "core:c"
import "vendor:x11/xlib"

// X11/extensions/Xrender.h
Xrender_Color :: struct {
	red:   c.ushort,
	green: c.ushort,
	blue:  c.ushort,
	alpha: c.ushort,
}

// X11/Xft/Xft.h
Xft_Color :: struct {
	pixel: c.ulong,
	color: Xrender_Color,
}

Xft_Glyph_Info :: struct {
	width:  c.ushort,
	height: c.ushort,
	x:      c.short,
	y:      c.short,
	x_off:  c.short,
	y_off:  c.short,
}

// Only the public fields matter to us; the FcPattern pointers are opaque.
Xft_Font :: struct {
	ascent:            c.int,
	descent:           c.int,
	height:            c.int,
	max_advance_width: c.int,
	charset:           rawptr,
	pattern:           rawptr,
}

foreign import libxft "system:Xft"

@(default_calling_convention = "c", link_prefix = "Xft")
foreign libxft {
	FontOpenName    :: proc(dpy: ^xlib.Display, screen: c.int, name: cstring) -> ^Xft_Font ---
	FontClose       :: proc(dpy: ^xlib.Display, font: ^Xft_Font) ---
	ColorAllocName  :: proc(dpy: ^xlib.Display, visual: ^xlib.Visual, cmap: xlib.Colormap, name: cstring, result: ^Xft_Color) -> b32 ---
	ColorFree       :: proc(dpy: ^xlib.Display, visual: ^xlib.Visual, cmap: xlib.Colormap, color: ^Xft_Color) ---
	DrawCreate      :: proc(dpy: ^xlib.Display, drawable: xlib.Drawable, visual: ^xlib.Visual, cmap: xlib.Colormap) -> rawptr ---
	DrawDestroy     :: proc(draw: rawptr) ---
	DrawStringUtf8  :: proc(draw: rawptr, color: ^Xft_Color, font: ^Xft_Font, x: c.int, y: c.int, string: cstring, len: c.int) ---
	DrawRect        :: proc(draw: rawptr, color: ^Xft_Color, x: c.int, y: c.int, width: c.uint, height: c.uint) ---
	TextExtentsUtf8 :: proc(dpy: ^xlib.Display, font: ^Xft_Font, string: cstring, len: c.int, extents: ^Xft_Glyph_Info) ---
}
