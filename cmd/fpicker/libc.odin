// The only libc surface left here is OpenBSD's confinement API. Everything
// else comes from core:sys/posix so it stays correct on both OpenBSD and the
// Linux machine used for development builds.
package main

import "core:c"

foreign import libc "system:c"

@(default_calling_convention = "c")
foreign libc {
	// Present on OpenBSD; only referenced from the `when ODIN_OS == .OpenBSD`
	// branch in sandbox.odin, so Linux builds never try to link them.
	pledge :: proc(promises: cstring, execpromises: cstring) -> c.int ---
	unveil :: proc(path: cstring, permissions: cstring) -> c.int ---
}
