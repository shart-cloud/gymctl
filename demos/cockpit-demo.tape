# Recorded with Charm VHS: https://github.com/charmbracelet/vhs
# Run via: ./scripts/record-demos.sh demos/cockpit-demo.tape

Output demos/out/cockpit-demo.gif

Set Shell "bash"
Set FontSize 14
Set Width 1320
Set Height 780
Set Padding 12
Set Theme "Catppuccin Mocha"
Set Framerate 24
Set TypingSpeed 55ms

Hide
Type "export PATH=$HOME/.local/bin:$PATH"
Enter
Sleep 200ms
Show

Type "gymctl cockpit gx-ia-ipv6-ext-ndp-001 --seed 77"
Enter
Sleep 1.8s

# Run tshark inside the embedded libghostty-vt terminal using auto-exported $CAPTURE_FILE
Type 'tshark -r "$CAPTURE_FILE" -Y "icmpv6.type==135 || icmpv6.type==136"'
Enter
Sleep 1.2s

Type 'tshark -r "$CAPTURE_FILE" -Y "ipv6.fraghdr" -T fields -e frame.number -e ipv6.fraghdr.ident -e udp.dstport'
Enter
Sleep 1.2s
Screenshot demos/out/cockpit-demo.png

# Enter Vim Normal mode (Ctrl+b), toggle Zen full-width terminal, then pop Brief back out
Ctrl+b
Sleep 500ms
Type ":zen"
Enter
Sleep 1.0s

Ctrl+b
Sleep 400ms
Type ":brief"
Enter
Sleep 1.0s

# Open Answers panel via :answers
Type ":answers"
Enter
Sleep 1.0s

# Quit cleanly
Ctrl+q
Sleep 400ms
