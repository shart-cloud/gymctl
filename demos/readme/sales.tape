Output demos/out/sales.gif
Set Shell "bash"
Set FontSize 16
Set Width 1280
Set Height 720
Set Padding 16
Set Theme "Catppuccin Mocha"
Set Framerate 12
Set TypingSpeed 45ms

Hide
Type@5ms 'export HOME="$DEMO_HOME" PATH="$DEMO_HOME:$PATH" PS1="gym ❯ "'
Enter
Type@5ms 'export GYMCTL_TASKS_DIRS="$PWD/examples/variants"'
Enter
Type@5ms "gymctl start quarterly-sales-summary --seed 4242 >/dev/null 2>&1"
Enter
Sleep 500ms
Type@5ms "cd ~/.gym/workdir/quarterly-sales-summary"
Enter
Type@5ms 'cp -R "$GYMCTL_TASKS_DIRS" variants && export GYMCTL_TASKS_DIRS=./variants && clear'
Enter
Sleep 300ms
Show
Type "cat artifacts/brief.txt artifacts/sales.csv"
Enter
Sleep 1.6s
Type "awk -F, '/^east,/ {n += $3} END {print n}' artifacts/sales.csv"
Enter
Sleep 1s
Type "gymctl grade --form"
Enter
Sleep 2s
Type "east"
Enter
Type "C"
Sleep 900ms
Enter
Type "41700"
Enter
Type "347.5"
Enter
Type "north,east"
Sleep 1.3s
Enter
Sleep 3s
