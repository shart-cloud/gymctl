# Recorded with Charm VHS: https://github.com/charmbracelet/vhs
# Run via: PATH="$PWD/demos/fixtures:$PWD/build:$PATH" ./scripts/record-demos.sh demos/bloom-coach-demo.tape

Output demos/out/bloom-coach-demo.gif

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

Type "HOME=/tmp/gymctl-bloom-demo-home PATH=$PWD/demos/fixtures:$PATH gymctl --tasks-dir ~/git/gx-prep/tasks coach --exercise gx-ia-decode-fields-001"
Enter
Sleep 1.5s
Screenshot demos/out/bloom-coach-idle.png

Type "why is my tshark http filter empty?"
Enter
Sleep 2.4s
Screenshot demos/out/bloom-coach-streaming.png
Sleep 3.6s
Screenshot demos/out/bloom-coach-final.png

# Expand thoughts ribbon
Ctrl+O
Sleep 500ms
Screenshot demos/out/bloom-coach-thoughts.png

# Bloom help modal
Type "?"
Sleep 800ms
Screenshot demos/out/bloom-coach-help.png
Escape
Sleep 300ms
Type "/quit"
Enter
Sleep 500ms
