#!/bin/sh
# Non-interactive checks plus a short interactive checklist.
set -e

cd "$(dirname "$0")/.."

echo "== daemon =="
./obctl ping

echo "== state =="
./obctl state | head -30

echo
echo "== manual checks =="
echo "1. Super+A opens the audio menu; arrow keys move; Enter applies; Esc cancels."
echo "2. Pick '+5%' and confirm output.level changed:"
echo "     sndioctl output.level"
echo "3. Super+Shift+A toggles the HUD; it should hide after ~6 seconds."
echo "4. Scripted set: ./obctl set output.level 0.5"
