# Recorded with Charm VHS: https://github.com/charmbracelet/vhs
# Run via: PATH="$PWD/demos/fixtures:$PWD/build:$PATH" ./scripts/record-demos.sh demos/ttyfx-check-demo.tape

Output demos/out/ttyfx-check-demo.gif

Set Shell "bash"
Set FontSize 14
Set Width 1200
Set Height 720
Set Padding 12
Set Theme "Catppuccin Mocha"
Set Framerate 24
Set TypingSpeed 45ms

Hide
Type "mkdir -p /tmp/gymctl-fx-demo-home && HOME=/tmp/gymctl-fx-demo-home gymctl --tasks-dir ~/git/gx-prep/tasks start gx-ia-decode-fields-001 >/dev/null 2>&1"
Enter
Sleep 400ms
Show

# Failing verdict: pulsing border, progress bar, and next-step hint animate in place
Type "HOME=/tmp/gymctl-fx-demo-home gymctl --tasks-dir ~/git/gx-prep/tasks check gx-ia-decode-fields-001"
Enter
Sleep 1.1s
Screenshot demos/out/ttyfx-check-fail.png
Sleep 1.6s

# Plain-text fallback when piped (no escape codes)
Type "HOME=/tmp/gymctl-fx-demo-home gymctl --tasks-dir ~/git/gx-prep/tasks check gx-ia-decode-fields-001 | tail -3"
Enter
Sleep 1.2s
