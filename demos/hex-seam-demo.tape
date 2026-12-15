# Recorded with Charm VHS: https://github.com/charmbracelet/vhs
# Run via: ./scripts/record-demos.sh demos/hex-seam-demo.tape

Output demos/out/hex-seam-demo.gif

Set Shell "bash"
Set FontSize 14
Set Width 1280
Set Height 760
Set Padding 12
Set Theme "Catppuccin Mocha"
Set Framerate 24
Set TypingSpeed 60ms

Hide
Type "export PATH=$HOME/.local/bin:$PATH"
Enter
Sleep 200ms
Show

Type "gymctl hex --topic ipv6 --seed 1"
Enter
Sleep 1.2s

# Move to byte 0x0E (14 = end of Ethernet, start of IPv6) and mark seam
Type "wwwll"
Sleep 350ms
Type "s"
Sleep 500ms

# Move to byte 0x36 (54 = 14 + 40B IPv6 fixed header) and mark seam
Type "jjjbb"
Sleep 350ms
Type "s"
Sleep 500ms

# Move to byte 0x46 (70 = after 16B IPv6 DestOpts Ext Header) and mark seam
Type "j"
Sleep 300ms
Type "s"
Sleep 500ms

# Move to byte 0x4E (78 = after 8B IPv6 Fragment Ext Header) and mark seam
Type "ww"
Sleep 300ms
Type "s"
Sleep 500ms

# Move to byte 0x56 (86 = after 8B UDP Header, start of Payload) and mark seam
Type "ww"
Sleep 300ms
Type "s"
Sleep 600ms

# Grade seams to show ✓ ALL SEAMS EXACT + color-coded protocol layer map!
Type "c"
Sleep 1.5s
Screenshot demos/out/hex-seam-demo.png

# Flip to Field Extraction mode and highlight target bytes
Type "f"
Sleep 900ms
Type "?"
Sleep 1.0s

# Quit cleanly
Escape
Sleep 300ms
Type "q"
Sleep 400ms
