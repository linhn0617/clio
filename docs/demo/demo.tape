# The README demo, recorded with VHS (https://github.com/charmbracelet/vhs).
# It runs clio against made-up sessions in a throwaway home, never real history.
#
#   cd docs/demo
#   export DEMO_HOME="$(mktemp -d)/home"
#   python3 make_home.py "$DEMO_HOME"
#   vhs demo.tape
Output demo.gif

Set Shell "bash"
Set FontSize 15
Set Width 1180
Set Height 520
Set Padding 18
Set TypingSpeed 40ms
Set Theme "Catppuccin Mocha"

Hide
Type "export HOME=$DEMO_HOME XDG_DATA_HOME=$DEMO_HOME/data PS1='$ ' && clear"
Enter
Show

Type "clio index"
Enter
Sleep 2s

Type "clio search 'rate limit'"
Enter
Sleep 4s

Type "clear && clio ask 'why was the test flaky'"
Enter
Sleep 7s

Type "clear && clio list"
Enter
Sleep 3s

Type "clear && clio tui"
Enter
Sleep 1500ms
Type "rate limit"
Sleep 3s
Down
Sleep 2s
Tab
Sleep 1500ms
Down
Sleep 2500ms
Escape
Sleep 500ms
