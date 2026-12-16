Output demos/out/cockpit.gif
Set Shell "bash"
Set FontSize 16
Set Width 1344
Set Height 720
Set Padding 16
Set Theme "Catppuccin Mocha"
Set Framerate 12
Set TypingSpeed 45ms

Hide
Type@5ms 'export HOME="$DEMO_HOME" PATH="$DEMO_HOME:$PATH" PS1="gym ❯ "'
Enter
Type@5ms "gymctl cockpit log-basics-first-steps"
Enter
Sleep 1.5s
Show
Sleep 2s
Ctrl+g
Sleep 1.5s
Ctrl+b
Sleep 500ms
Type "/"
Sleep 700ms
Type@90ms "coach"
Sleep 500ms
Enter
Sleep 700ms
Type "How do I group the entries?"
Enter
Sleep 5s
Ctrl+b
Sleep 300ms
Type "i"
Sleep 400ms
Type "awk '/Failed/ {print $6}' artifacts/auth.log | sort | uniq -c"
Enter
Sleep 1.5s
Ctrl+a
Sleep 900ms
Type "5"
Tab
Type "admin"
Enter
Sleep 1s
Ctrl+k
Sleep 3s
Hide
Ctrl+q
