// One picker per X session. A fixed AF_UNIX socket is enough for v1 (no
// second pane yet); `fpicker toggle` is just a client that writes TOGGLE.
package main

import "core:c"
import "core:fmt"
import "core:os"
import "core:strings"
import "core:sys/posix"

ipc_runtime_dir :: proc(home: string) -> string {
	xdg := os.get_env_alloc("XDG_RUNTIME_DIR", context.allocator)
	if xdg != "" {
		return strings.concatenate({xdg, "/fpicker"}, context.allocator)
	}
	return strings.concatenate({home, "/.fpicker"}, context.allocator)
}

ipc_socket_path :: proc(home: string) -> string {
	return strings.concatenate({ipc_runtime_dir(home), "/fpicker.sock"}, context.allocator)
}

// Version 1 of the protocol is one line: "TOGGLE\n". Unknown lines are
// ignored on purpose, so a future client can add verbs without breaking us.
ipc_addr :: proc(path: string) -> (addr: posix.sockaddr_un, socklen: posix.socklen_t) {
	n := min(len(path), len(addr.sun_path) - 1)
	addr.sun_family = .UNIX
	for i in 0..<n {
		addr.sun_path[i] = c.char(path[i])
	}
	addr.sun_path[n] = 0
	// Two bytes of family/length header, the path, then its NUL.
	when ODIN_OS == .OpenBSD {
		addr.sun_len = c.uchar(2 + n + 1)
	}
	return addr, posix.socklen_t(2 + n + 1)
}

ipc_client :: proc(home: string) -> int {
	path := ipc_socket_path(home)
	fd := posix.socket(.UNIX, .STREAM)
	if c.int(fd) < 0 {
		fmt.eprintln("fpicker: socket failed")
		return 1
	}
	defer posix.close(fd)

	addr, addrlen := ipc_addr(path)
	if c.int(posix.connect(fd, cast(^posix.sockaddr)&addr, addrlen)) < 0 {
		fmt.eprintln("fpicker: is fpicker running?")
		return 1
	}
	msg := [7]u8{'T', 'O', 'G', 'G', 'L', 'E', '\n'}
	_ = posix.write(fd, &msg[0], c.size_t(len(msg)))
	return 0
}

ipc_server_init :: proc(home: string) -> posix.FD {
	dir := ipc_runtime_dir(home)
	_ = posix.mkdir(cstr(dir), posix.mode_t{.IRUSR, .IWUSR, .IXUSR})

	path := ipc_socket_path(home)
	_ = posix.unlink(cstr(path)) // discard a stale socket from a previous session

	fd := posix.socket(.UNIX, .STREAM)
	if c.int(fd) < 0 {
		fmt.eprintln("fpicker: socket failed")
		return posix.FD(-1)
	}

	addr, addrlen := ipc_addr(path)
	if c.int(posix.bind(fd, cast(^posix.sockaddr)&addr, addrlen)) < 0 {
		fmt.eprintln("fpicker: bind failed")
		posix.close(fd)
		return posix.FD(-1)
	}
	if c.int(posix.listen(fd, 8)) < 0 {
		fmt.eprintln("fpicker: listen failed")
		posix.close(fd)
		return posix.FD(-1)
	}
	return fd
}

// Returns true if a TOGGLE arrived. The event loop only calls this after
// poll() reports the listening socket readable, so accept() will not block.
ipc_pending_toggle :: proc(fd: posix.FD) -> bool {
	peer := posix.accept(fd, nil, nil)
	if c.int(peer) < 0 {
		return false
	}
	defer posix.close(peer)

	// A client can connect before it writes. Do not let a stalled peer block
	// the whole UI: wait for the first byte with a short grace period, then
	// read only what is already available.
	pfd := posix.pollfd{fd = peer, events = {.IN}}
	if posix.poll(&pfd, 1, 100) <= 0 {
		return false
	}

	buf: [256]u8
	n64 := posix.read(peer, &buf[0], c.size_t(len(buf) - 1))
	if n64 <= 0 {
		return false
	}
	n := int(n64)
	buf[n] = 0
	return strings.contains(string(buf[0:n]), "TOGGLE")
}
