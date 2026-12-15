# Recorded with Charm VHS: https://github.com/charmbracelet/vhs
# Run via: PATH="$PWD/build:$PATH" ./scripts/record-demos.sh demos/bloom-shell-demo.tape

Output demos/out/bloom-shell-demo.gif

Set Shell "bash"
Set FontSize 14
Set Width 1320
Set Height 820
Set Padding 12
Set Theme "Catppuccin Mocha"
Set Framerate 24
Set TypingSpeed 45ms

Hide
Type "mkdir -p /tmp/gymctl-bloom-demo-home"
Enter
Sleep 150ms
Show

Type "HOME=/tmp/gymctl-bloom-demo-home gymctl shell --tasks-dir ~/git/gx-prep/tasks"
Enter
Sleep 1.4s
Screenshot demos/out/bloom-shell-home.png

# Track select -> exercise list -> detail
Enter
Sleep 450ms
Enter
Sleep 450ms
Down
Sleep 250ms
Screenshot demos/out/bloom-shell-list.png
Enter
Sleep 700ms
Screenshot demos/out/bloom-shell-detail.png

# Bloom modal help layer (backdrop + slide/fade + border grid)
Type "?"
Sleep 800ms
Screenshot demos/out/bloom-shell-help.png
Escape
Sleep 350ms

# Back to home and quit
Type "b"
Sleep 200ms
Type "b"
Sleep 200ms
Type "q"
Sleep 500ms
