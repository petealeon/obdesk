#!/bin/sh
# Build the picker with the Odin compiler. On OpenBSD the Xft headers and
# libraries live under /usr/X11R6, which is not on the default linker path.
set -eu
cd "$(dirname "$0")/../.."

ODIN=${ODIN:-odin}

set -- -vet -out:./fpicker
if [ "$(uname -s)" = "OpenBSD" ]; then
	set -- "$@" "-extra-linker-flags:-L/usr/X11R6/lib"
fi

"$ODIN" build ./cmd/fpicker "$@"
echo "built ./fpicker"
