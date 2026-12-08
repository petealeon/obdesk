// Directory listing and small path helpers. Entries live in the picker's
// arena and are replaced wholesale whenever the directory is reloaded.
package main

import "core:mem"
import "core:os"
import "core:slice"
import "core:strings"

Entry :: struct {
	name:   string,
	is_dir: bool,
}

load_directory :: proc(path: string, alloc: mem.Allocator) -> (entries: []Entry, err: os.Error) {
	fis, read_err := os.read_all_directory_by_path(path, alloc)
	if read_err != nil {
		return nil, read_err
	}

	result := make([]Entry, len(fis), alloc)
	n := 0
	for fi in fis {
		if fi.name == "." || fi.name == ".." {
			continue
		}
		name := strings.clone(fi.name, alloc) or_continue
		result[n] = Entry{name = name, is_dir = fi.type == .Directory}
		n += 1
	}
	result = result[:n]
	slice.sort_by(result, entry_less)
	return result, nil
}

entry_less :: proc(a, b: Entry) -> bool {
	// Directories first, then case-insensitive byte order.
	if a.is_dir != b.is_dir {
		return a.is_dir
	}
	i := 0
	for i < len(a.name) && i < len(b.name) {
		ca := lower_byte(a.name[i])
		cb := lower_byte(b.name[i])
		if ca != cb {
			return ca < cb
		}
		i += 1
	}
	return len(a.name) < len(b.name)
}

lower_byte :: proc(b: u8) -> u8 {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

is_hidden :: proc(name: string) -> bool {
	return len(name) > 0 && name[0] == '.'
}

// Case-insensitive substring match: type-to-filter, not fuzzy matching.
matches_filter :: proc(name: string, filter: string) -> bool {
	if len(filter) == 0 {
		return true
	}
	if len(filter) > len(name) {
		return false
	}
	last := len(name) - len(filter)
	for start in 0..=last {
		ok := true
		for i in 0..<len(filter) {
			if lower_byte(name[start + i]) != lower_byte(filter[i]) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// Callers treat these as frame-local: draw() frees the temp allocator on
// entry, so per-row path construction does not grow the heap.
join_path :: proc(dir, name: string) -> string {
	if dir == "/" {
		return strings.concatenate({"/", name}, context.temp_allocator)
	}
	return strings.concatenate({dir, "/", name}, context.temp_allocator)
}

parent_path :: proc(path: string) -> string {
	if path == "/" || path == "" {
		return "/"
	}
	// Ignore a trailing slash (except on root, handled above).
	end := len(path)
	if end > 1 && path[end - 1] == '/' {
		end -= 1
	}
	i := end - 1
	for i > 0 && path[i] != '/' {
		i -= 1
	}
	if i <= 0 {
		return "/"
	}
	return path[:i]
}
