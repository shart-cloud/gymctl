# Recorded with Charm VHS: https://github.com/charmbracelet/vhs
# Run via: ./scripts/record-demos.sh demos/hex-seam-demo.tape

Output demos/out/hex-seam-demo.gif

Set Shell "bash"
Set FontSize 14
Set Width 1300
Set Height 800
Set Padding 12
Set Theme "Catppuccin Mocha"
Set Framerate 24
Set TypingSpeed 45ms

Hide
Type "export PATH=$HOME/.local/bin:$PATH"
Enter
Sleep 200ms
Show

# SEAMSWEEP title screen with telemetry adaptive focus
Type "gymctl hex --topic ipv6 --seed 1"
Enter
Sleep 1.6s
Screenshot demos/out/seamsweep-intro.png

# Jack in
Space
Sleep 800ms

# Lock first seam at 0x0E (14 = end of Ethernet, start of IPv6): piece spawns
Type "llllllllllllll"
Sleep 250ms
Type "s"
Sleep 650ms

# Hard-drop the IPv6 piece into the layer stack
Type "e"
Sleep 450ms

# Lock remaining seams: 0x36, 0x46, 0x4E, 0x56
Type "llllllllllllllllllllllllllllllllllllllll"
Sleep 200ms
Type "s"
Sleep 300ms
Type "e"
Sleep 200ms
Type "llllllllllllllll"
Sleep 150ms
Type "s"
Sleep 250ms
Type "llllllll"
Sleep 150ms
Type "s"
Sleep 250ms
Type "llllllll"
Sleep 150ms
Type "s"
Sleep 700ms
Screenshot demos/out/hex-seam-demo.png

# Advance to the next adaptive packet
Enter
Sleep 600ms

# Field Atlas — every decoded field in the packet (offset, value, hex, tshark filter)
Type "f"
Sleep 700ms
Type "jjjj"
Sleep 500ms
Screenshot demos/out/seamsweep-atlas.png
Escape
Sleep 300ms

# Field Quiz — decode values by hand; highlight bytes in the hex dump
Type "v"
Sleep 500ms
Type "?"
Sleep 400ms
Type "60"
Enter
Sleep 800ms
Escape
Sleep 300ms

# Help overlay
Type "?"
Sleep 700ms
Escape
Sleep 300ms

# Quit cleanly
Type "q"
Sleep 500ms
