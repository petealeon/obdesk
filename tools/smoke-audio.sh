#!/bin/sh
# Non-interactive checks plus a short interactive checklist.
set -e

cd "$(dirname "$0")/.."

echo "== helpers =="
for f in obdeskd obctl obhud obhold obwaitwin obmenu; do
	if [ -x "./$f" ]; then
		echo "ok: ./$f"
	else
		echo "missing: ./$f (run make)"
	fi
done

echo
echo "== daemon =="
./obctl ping

echo
echo "== state =="
./obctl state | head -40

echo
echo "== manual checks =="
echo "1. Super+A opens the audio overlay; arrow keys move; Enter applies; Esc cancels."
echo "2. Press 1..n in the overlay and confirm the output changes immediately."
echo "3. Select an application and confirm the volume keys follow it."
echo "4. Super+Shift+A toggles the HUD; a volume change hides it after ~2 seconds."
echo "5. Launch a watched app (for example firefox) and look for 'Opening Firefox'."
echo "6. Scripted set: ./obctl set output.level 0.5"
