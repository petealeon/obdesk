// OpenBSD confinement. The picker browses and reads; it never writes user
// files.
//
// unveil limits the filesystem to $HOME plus the system directories Xlib and
// the locale code may touch lazily. execve(2) discards unveils (see
// unveil(2)), so a `--exec` child starts with a normal filesystem view.
//
// pledge then restricts the syscall set:
//   stdio       libc, poll, memory and fd operations
//   rpath       read directories inside the unveiled view
//   unix        accept on the control socket
//   proc/exec   fork and launch a `--exec` action
//
// No wpath/cpath: nothing here creates or modifies files after startup. The
// socket directory and stale socket are handled before this runs.
package main

import "core:strings"

sandbox_start :: proc(home: string) {
	when ODIN_OS == .OpenBSD {
		_ = unveil(cstr(home), "r")
		// Fontconfig, iconv, and terminfo live here; Xlib can load them lazily
		// while translating keys.
		_ = unveil("/usr", "r")
		_ = unveil("/etc", "r")
		_ = unveil(nil, nil) // lock the list before pledging

		_ = pledge("stdio rpath unix proc exec", nil)
	}
}

// NUL-terminate into temporary storage; strings from the arena and from
// strformat are not guaranteed to have a trailing NUL.
cstr :: proc(s: string) -> cstring {
	c, _ := strings.clone_to_cstring(s, context.temp_allocator)
	return c
}
